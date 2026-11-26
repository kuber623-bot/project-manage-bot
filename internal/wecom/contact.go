package wecom

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Member struct {
	UserID string
	Name   string
}

type ContactResolver interface {
	Resolve(ctx context.Context, name string) ([]Member, error)
}

// ContactClient 通过通讯录接口解析成员，secret 需通讯录读取权限。
type ContactClient struct {
	corpID string
	secret string
	client *http.Client

	mu            sync.Mutex
	token         string
	tokenExpire   time.Time
	members       []Member
	membersExpire time.Time
}

func NewContactClient(corpID, secret string) *ContactClient {
	return &ContactClient{
		corpID: corpID,
		secret: secret,
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

// Resolve 优先精确匹配姓名或 userid，否则返回最多 10 个包含匹配。
func (c *ContactClient) Resolve(ctx context.Context, name string) ([]Member, error) {
	members, err := c.listMembers(ctx)
	if err != nil {
		return nil, err
	}
	keyword := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	if keyword == "" {
		return nil, nil
	}
	var exact, fuzzy []Member
	for _, m := range members {
		if m.Name == keyword || m.UserID == keyword {
			exact = append(exact, m)
			continue
		}
		if strings.Contains(m.Name, keyword) && len(fuzzy) < 10 {
			fuzzy = append(fuzzy, m)
		}
	}
	if len(exact) > 0 {
		return exact, nil
	}
	return fuzzy, nil
}

func (c *ContactClient) listMembers(ctx context.Context) ([]Member, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if time.Now().Before(c.membersExpire) && c.members != nil {
		return c.members, nil
	}
	token, err := c.accessTokenLocked(ctx)
	if err != nil {
		return nil, err
	}
	endpoint := fmt.Sprintf("https://qyapi.weixin.qq.com/cgi-bin/user/list?access_token=%s&department_id=1&fetch_child=1",
		url.QueryEscape(token))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var result struct {
		ErrCode  int    `json:"errcode"`
		ErrMsg   string `json:"errmsg"`
		UserList []struct {
			UserID string `json:"userid"`
			Name   string `json:"name"`
		} `json:"userlist"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("解析通讯录响应失败: %w", err)
	}
	if result.ErrCode != 0 {
		return nil, fmt.Errorf("通讯录接口错误 %d: %s", result.ErrCode, result.ErrMsg)
	}
	members := make([]Member, 0, len(result.UserList))
	for _, u := range result.UserList {
		members = append(members, Member{UserID: u.UserID, Name: u.Name})
	}
	c.members = members
	c.membersExpire = time.Now().Add(10 * time.Minute)
	return members, nil
}

func (c *ContactClient) accessTokenLocked(ctx context.Context) (string, error) {
	if c.token != "" && time.Now().Before(c.tokenExpire) {
		return c.token, nil
	}
	endpoint := fmt.Sprintf("https://qyapi.weixin.qq.com/cgi-bin/gettoken?corpid=%s&corpsecret=%s",
		url.QueryEscape(c.corpID), url.QueryEscape(c.secret))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var result struct {
		ErrCode     int    `json:"errcode"`
		ErrMsg      string `json:"errmsg"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return "", fmt.Errorf("解析 access_token 响应失败: %w", err)
	}
	if result.ErrCode != 0 || result.AccessToken == "" {
		return "", fmt.Errorf("获取 access_token 失败 %d: %s", result.ErrCode, result.ErrMsg)
	}
	c.token = result.AccessToken
	// 提前 5 分钟过期，避免边界失效。
	c.tokenExpire = time.Now().Add(time.Duration(result.ExpiresIn-300) * time.Second)
	return c.token, nil
}
