package app

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kuber623/project-manage-bot/internal/domain"
	"github.com/kuber623/project-manage-bot/internal/store"
	"github.com/kuber623/project-manage-bot/internal/wecom"
)

// timeNow 便于测试替换时间。
var timeNow = time.Now

type Service struct {
	store           *store.Store
	sender          wecom.Sender
	resolver        wecom.ContactResolver
	fallbackWebhook string
	now             func() time.Time
}

// New 创建应用服务，fallbackWebhook 可为空。
func New(st *store.Store, sender wecom.Sender, resolver wecom.ContactResolver, fallbackWebhook string) *Service {
	return &Service{store: st, sender: sender, resolver: resolver, fallbackWebhook: fallbackWebhook, now: timeNow}
}

// Outbound 处理结果，包含文字回复与待发送卡片。
type Outbound struct {
	ReplyText string
	ChatID    string
	Cards     []wecom.Card
}

func reply(text string) Outbound {
	return Outbound{ReplyText: text}
}

func cards(chatID string, cs ...wecom.Card) Outbound {
	return Outbound{ChatID: chatID, Cards: cs}
}

func (s *Service) Handle(ctx context.Context, msg *wecom.Inbound) (Outbound, error) {
	eventID := msg.MsgID
	if eventID == "" {
		sum := sha1.Sum([]byte(fmt.Sprintf("%s|%s|%s|%d", msg.FromUserName, msg.Event, msg.EventKey, msg.CreateTime)))
		eventID = "auto:" + hex.EncodeToString(sum[:])
	}
	seen, err := s.store.HasEvent(ctx, eventID)
	if err != nil {
		return Outbound{}, err
	}
	if seen {
		return Outbound{}, nil
	}

	chatID := msg.ChatID
	if chatID == "" {
		chatID = msg.FromUserName
	}
	userID := msg.FromUserName

	var out Outbound
	switch msg.MsgType {
	case "event":
		out, err = s.handleEvent(ctx, chatID, userID, msg)
	case "text":
		out, err = s.handleText(ctx, chatID, userID, wecom.CleanText(msg.Content))
	default:
		out = reply("目前只支持文字操作，发送「菜单」查看可用功能。")
	}
	if err != nil {
		return Outbound{}, err
	}
	if out.ChatID == "" {
		out.ChatID = chatID
	}
	// 处理成功后再标记事件已消费，失败时允许企微重试。
	if _, err := s.store.MarkEventSeen(ctx, eventID); err != nil {
		return Outbound{}, err
	}
	return out, nil
}

func (s *Service) handleEvent(ctx context.Context, chatID, userID string, msg *wecom.Inbound) (Outbound, error) {
	switch msg.Event {
	case "template_card_event":
		return s.handleAction(ctx, chatID, userID, msg.EventKey)
	case "enter_chat":
		return cards(chatID, menuCard()), nil
	default:
		return Outbound{}, nil
	}
}

func (s *Service) handleAction(ctx context.Context, chatID, userID, key string) (Outbound, error) {
	configured, err := s.channelConfigured(ctx, chatID)
	if err != nil {
		return Outbound{}, err
	}
	if !configured {
		return reply(channelPrompt), nil
	}

	switch {
	case key == "menu:create":
		return cards(chatID, templatesCards()...), nil
	case key == "menu:progress":
		return s.progress(ctx, chatID)
	case key == "menu:mine":
		return s.myNodes(ctx, userID)
	case key == "create:confirm":
		return s.finishCreate(ctx, chatID, userID)
	case key == "create:cancel":
		_ = s.store.DeleteWizard(ctx, chatID, userID)
		return reply("已取消创建项目。"), nil
	case strings.HasPrefix(key, "create:start:"):
		idx, err := strconv.Atoi(strings.TrimPrefix(key, "create:start:"))
		if err != nil {
			return reply("无法识别的节点。"), nil
		}
		return s.chooseStartNode(ctx, chatID, userID, idx)
	case strings.HasPrefix(key, "tpl:"):
		return s.startCreate(ctx, chatID, userID, strings.TrimPrefix(key, "tpl:"))
	case strings.HasPrefix(key, "project:"):
		id, err := strconv.ParseInt(strings.TrimPrefix(key, "project:"), 10, 64)
		if err != nil {
			return reply("无法识别的项目。"), nil
		}
		return s.projectDetail(ctx, chatID, id)
	case strings.HasPrefix(key, "node:"):
		return s.handleNodeAction(ctx, chatID, userID, key)
	case strings.HasPrefix(key, "pickowner:"):
		return s.pickOwner(ctx, chatID, userID, strings.TrimPrefix(key, "pickowner:"))
	default:
		return reply("无法识别的操作，发送「菜单」重新开始。"), nil
	}
}

func (s *Service) handleNodeAction(ctx context.Context, chatID, userID, key string) (Outbound, error) {
	parts := strings.Split(key, ":")
	if len(parts) == 2 {
		id, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			return reply("无法识别的节点。"), nil
		}
		p, n, err := s.nodeContext(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return reply("节点不存在或已被删除。"), nil
		}
		if err != nil {
			return Outbound{}, err
		}
		extensions, err := s.store.ListNodeExtensions(ctx, n.ID)
		if err != nil {
			return Outbound{}, err
		}
		return cards(chatID, nodeCard(p, n, userID, extensions)), nil
	}
	if len(parts) != 3 {
		return reply("无法识别的操作。"), nil
	}
	op := parts[1]
	id, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return reply("无法识别的节点。"), nil
	}
	p, n, err := s.nodeContext(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return reply("节点不存在或已被删除。"), nil
	}
	if err != nil {
		return Outbound{}, err
	}

	switch op {
	case "submit":
		if !canSubmit(p, n, userID) {
			return reply("只有该节点的负责人或项目负责人可以提交交付物。"), nil
		}
		if err := s.saveSession(ctx, chatID, userID, fmt.Sprintf("submit:%d", n.ID), nil); err != nil {
			return Outbound{}, err
		}
		return cards(chatID, inputCard("提交交付物",
			fmt.Sprintf("请发送「%s」的交付物链接或说明。\n交付内容要求：%s\n发送「取消」可退出。", n.Name, n.DeliverableHint))), nil

	case "approve":
		if p.OwnerUserID != userID {
			return reply("只有项目负责人可以验收。"), nil
		}
		if err := n.Approve(userID, s.now()); err != nil {
			return reply("当前状态不能验收。"), nil
		}
		if err := s.store.UpdateNode(ctx, n); err != nil {
			return Outbound{}, err
		}
		s.audit(ctx, userID, "node.approve", fmt.Sprintf("node:%d", n.ID), "")
		_ = s.enqueueNow(ctx, store.JobReviewResult, p.ID, n.ID)
		return reply(fmt.Sprintf("已通过「%s」的交付物，节点完成。", n.Name)), nil

	case "reject":
		if p.OwnerUserID != userID {
			return reply("只有项目负责人可以验收。"), nil
		}
		if err := s.saveSession(ctx, chatID, userID, fmt.Sprintf("reject:%d", n.ID), nil); err != nil {
			return Outbound{}, err
		}
		return cards(chatID, inputCard("驳回交付物", fmt.Sprintf("请发送「%s」的驳回原因。", n.Name))), nil

	case "extend":
		if !canSubmit(p, n, userID) || n.Status == domain.NodeApproved {
			return reply("只有节点负责人可以申请延期。"), nil
		}
		if err := s.saveSession(ctx, chatID, userID, fmt.Sprintf("extend_due:%d", n.ID), nil); err != nil {
			return Outbound{}, err
		}
		return cards(chatID, inputCard("申请延期",
			fmt.Sprintf("节点「%s」当前截止 %s。\n请发送新的截止日期（需晚于当前时间），如 2026-12-01、明天、3天后。",
				n.Name, n.DueAt.Format("2006-01-02")))), nil

	case "due":
		if p.OwnerUserID != userID {
			return reply("只有项目负责人可以修改截止时间。"), nil
		}
		if err := s.saveSession(ctx, chatID, userID, fmt.Sprintf("due:%d", n.ID), nil); err != nil {
			return Outbound{}, err
		}
		return cards(chatID, inputCard("修改截止时间", "请发送新的截止日期，如 2026-12-01、明天、3天后。")), nil

	case "owner":
		if p.OwnerUserID != userID {
			return reply("只有项目负责人可以修改负责人。"), nil
		}
		if err := s.saveSession(ctx, chatID, userID, fmt.Sprintf("owner:%d", n.ID), nil); err != nil {
			return Outbound{}, err
		}
		return cards(chatID, inputCard("修改负责人", "请发送新的负责人姓名，或输入「我」。")), nil
	}
	return reply("无法识别的节点操作。"), nil
}

func (s *Service) progress(ctx context.Context, chatID string) (Outbound, error) {
	projects, err := s.store.ListProjectsByChat(ctx, chatID)
	if err != nil {
		return Outbound{}, err
	}
	if len(projects) == 0 {
		return reply("当前群还没有进行中的项目，发送「创建项目」开始。"), nil
	}
	progresses := make(map[int64]domain.Progress, len(projects))
	now := s.now()
	for _, p := range projects {
		nodes, err := s.store.ListNodes(ctx, p.ID)
		if err != nil {
			return Outbound{}, err
		}
		progresses[p.ID] = domain.BuildProgress(nodes, now)
	}
	return cards(chatID, projectsCards(projects, progresses)...), nil
}

func (s *Service) projectDetail(ctx context.Context, chatID string, projectID int64) (Outbound, error) {
	p, err := s.store.GetProject(ctx, projectID)
	if errors.Is(err, store.ErrNotFound) {
		return reply("项目不存在或已被删除。"), nil
	}
	if err != nil {
		return Outbound{}, err
	}
	nodes, err := s.store.ListNodes(ctx, projectID)
	if err != nil {
		return Outbound{}, err
	}
	return cards(chatID, projectDetailCards(p, nodes, "")...), nil
}

func (s *Service) myNodes(ctx context.Context, userID string) (Outbound, error) {
	nodes, err := s.store.ListNodeByOwner(ctx, userID)
	if err != nil {
		return Outbound{}, err
	}
	if len(nodes) == 0 {
		return reply("你当前没有待处理的节点。"), nil
	}
	names := make(map[int64]string)
	for _, n := range nodes {
		if _, ok := names[n.ProjectID]; ok {
			continue
		}
		p, err := s.store.GetProject(ctx, n.ProjectID)
		if err != nil {
			return Outbound{}, err
		}
		names[p.ID] = p.Name
	}
	return cards("", myNodesCards(nodes, names)...), nil
}

func (s *Service) handleText(ctx context.Context, chatID, userID, text string) (Outbound, error) {
	if text == "" {
		return reply("发送「菜单」查看可用操作。"), nil
	}
	// 群内直接粘贴群机器人 Webhook 即可完成配置，无需改环境变量或重启。
	if url, ok := extractWebhookURL(text); ok {
		if err := s.store.SetChatWebhook(ctx, chatID, url, userID, s.now()); err != nil {
			return Outbound{}, err
		}
		s.audit(ctx, userID, "chat.webhook", chatID, "configured")
		return reply("发送通道已配置完成，本群的项目通知将发到这里。\n发送「菜单」开始使用。"), nil
	}
	if text == "取消" || strings.EqualFold(text, "cancel") {
		_ = s.store.DeleteWizard(ctx, chatID, userID)
		return reply("已取消当前操作。"), nil
	}
	if text == "配置" || text == "配置通道" || text == "设置通道" || strings.EqualFold(text, "webhook") {
		return reply(s.channelHelp(ctx, chatID)), nil
	}
	configured, err := s.channelConfigured(ctx, chatID)
	if err != nil {
		return Outbound{}, err
	}
	if !configured {
		return reply(channelPrompt), nil
	}
	if w, ok, err := s.activeSession(ctx, chatID, userID); err != nil {
		return Outbound{}, err
	} else if ok {
		return s.continueSession(ctx, chatID, userID, w, text)
	}

	lower := strings.ToLower(text)
	switch {
	case strings.Contains(text, "菜单") || strings.Contains(text, "帮助") || lower == "help" || lower == "hi" || strings.Contains(text, "开始"):
		return cards(chatID, menuCard()), nil
	case strings.Contains(text, "创建") || strings.Contains(text, "新建") || strings.Contains(text, "建项目"):
		return cards(chatID, templatesCards()...), nil
	case strings.Contains(text, "我的") || strings.Contains(text, "待办"):
		out, err := s.myNodes(ctx, userID)
		if err == nil && out.ChatID == "" {
			out.ChatID = chatID
		}
		return out, err
	case strings.Contains(text, "进度") || strings.Contains(text, "查看"):
		return s.progress(ctx, chatID)
	default:
		return Outbound{
			ReplyText: "没有识别这条指令。可以从下面的卡片操作，或发送「创建项目」「进度」「我的节点」。",
			ChatID:    chatID,
			Cards:     []wecom.Card{menuCard()},
		}, nil
	}
}

func (s *Service) nodeContext(ctx context.Context, nodeID int64) (domain.Project, domain.Node, error) {
	n, err := s.store.GetNode(ctx, nodeID)
	if err != nil {
		return domain.Project{}, domain.Node{}, err
	}
	p, err := s.store.GetProject(ctx, n.ProjectID)
	if err != nil {
		return domain.Project{}, domain.Node{}, err
	}
	return p, n, nil
}

func canSubmit(p domain.Project, n domain.Node, userID string) bool {
	return n.OwnerUserID == userID || p.OwnerUserID == userID
}

func (s *Service) activeSession(ctx context.Context, chatID, userID string) (store.WizardSession, bool, error) {
	w, ok, err := s.store.GetWizard(ctx, chatID, userID)
	if err != nil || !ok {
		return w, ok, err
	}
	if s.now().After(w.ExpiresAt) {
		_ = s.store.DeleteWizard(ctx, chatID, userID)
		return store.WizardSession{}, false, nil
	}
	return w, true, nil
}

func (s *Service) saveSession(ctx context.Context, chatID, userID, step string, draft any) error {
	data := []byte("{}")
	if draft != nil {
		var err error
		data, err = json.Marshal(draft)
		if err != nil {
			return err
		}
	}
	return s.store.SaveWizard(ctx, store.WizardSession{
		ChatID:    chatID,
		UserID:    userID,
		Step:      step,
		DraftJSON: string(data),
		ExpiresAt: s.now().Add(30 * time.Minute),
	})
}

func (s *Service) enqueueNow(ctx context.Context, kind string, projectID, nodeID int64) error {
	now := s.now()
	_, err := s.store.EnqueueJob(ctx, kind, projectID, nodeID, now.Format("2006-01-02T15:04:05.000000000"), now)
	return err
}

func (s *Service) audit(ctx context.Context, actor, action, target, detail string) {
	_ = s.store.AppendAudit(ctx, actor, action, target, detail, s.now())
}

// resolveOwner 未配置通讯录时，将输入直接当作成员账号。
func (s *Service) resolveOwner(ctx context.Context, input, sender string) ([]wecom.Member, error) {
	input = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(input), "@"))
	if input == "我" || input == "自己" {
		return []wecom.Member{{UserID: sender, Name: sender}}, nil
	}
	if s.resolver == nil {
		if input == "" {
			return nil, nil
		}
		return []wecom.Member{{UserID: input, Name: input}}, nil
	}
	return s.resolver.Resolve(ctx, input)
}

const webhookPrefix = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key="

const channelPrompt = "当前群还没有配置消息发送通道。\n请群管理员在群里添加一个「群机器人」，把它的 Webhook 地址直接发给我（" +
	webhookPrefix + "...）。配置后即可正常使用。"

// extractWebhookURL 仅接受 qyapi 官方域名的 Webhook。
func extractWebhookURL(text string) (string, bool) {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 {
		return "", false
	}
	candidate := fields[0]
	if !strings.HasPrefix(candidate, webhookPrefix) || len(candidate) <= len(webhookPrefix) {
		return "", false
	}
	return candidate, true
}

func (s *Service) channelConfigured(ctx context.Context, chatID string) (bool, error) {
	if s.fallbackWebhook != "" {
		return true, nil
	}
	_, ok, err := s.store.GetChatWebhook(ctx, chatID)
	return ok, err
}

func (s *Service) channelHelp(ctx context.Context, chatID string) string {
	if s.fallbackWebhook != "" {
		return "当前使用全局发送通道。如需改为本群专用，请直接发送群机器人 Webhook 地址。"
	}
	url, ok, err := s.store.GetChatWebhook(ctx, chatID)
	if err != nil || !ok {
		return channelPrompt
	}
	return "本群已配置发送通道（" + maskWebhook(url) + "）。如需更换，请直接发送新的 Webhook 地址。"
}

func maskWebhook(url string) string {
	const keep = 8
	key := strings.TrimPrefix(url, webhookPrefix)
	if len(key) <= keep {
		return webhookPrefix + "***"
	}
	return webhookPrefix + key[:keep] + "***"
}
