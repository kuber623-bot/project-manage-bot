package wecom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

var ErrSenderNotConfigured = errors.New("未配置企业微信发送通道（WECOM_WEBHOOK_URL）")

// Sender 出站消息通道，当前实现为群机器人 Webhook。
type Sender interface {
	SendText(ctx context.Context, chatID, content string, mentionUserIDs []string) error
	SendCard(ctx context.Context, chatID string, card Card) error
}

// WebhookSender 群机器人 Webhook 发送器；Webhook 绑定单个群，MVP 假定所有项目共用一个项目群。
type WebhookSender struct {
	url    string
	client *http.Client
}

func NewWebhookSender(url string) *WebhookSender {
	return &WebhookSender{url: url, client: &http.Client{Timeout: 10 * time.Second}}
}

func (w *WebhookSender) SendText(ctx context.Context, _ string, content string, mentionUserIDs []string) error {
	return w.SendTextTo(ctx, w.url, content, mentionUserIDs)
}

func (w *WebhookSender) SendTextTo(ctx context.Context, webhookURL, content string, mentionUserIDs []string) error {
	text := map[string]any{"content": content}
	if len(mentionUserIDs) > 0 {
		text["mentioned_list"] = mentionUserIDs
	}
	return w.post(ctx, webhookURL, map[string]any{"msgtype": "text", "text": text})
}

func (w *WebhookSender) SendCard(ctx context.Context, _ string, card Card) error {
	return w.SendCardTo(ctx, w.url, card)
}

func (w *WebhookSender) SendCardTo(ctx context.Context, webhookURL string, card Card) error {
	return w.post(ctx, webhookURL, map[string]any{"msgtype": "template_card", "template_card": card})
}

func (w *WebhookSender) post(ctx context.Context, webhookURL string, payload any) error {
	if webhookURL == "" {
		return ErrSenderNotConfigured
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("企微 Webhook 返回 %d: %s", resp.StatusCode, string(data))
	}
	var result struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return fmt.Errorf("解析企微响应失败: %w", err)
	}
	if result.ErrCode != 0 {
		return fmt.Errorf("企微 Webhook 错误 %d: %s", result.ErrCode, result.ErrMsg)
	}
	return nil
}
