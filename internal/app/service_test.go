package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kuber623/project-manage-bot/internal/domain"
	"github.com/kuber623/project-manage-bot/internal/store"
	"github.com/kuber623/project-manage-bot/internal/wecom"
)

type testEnv struct {
	t     *testing.T
	svc   *Service
	store *store.Store
	seq   int
	now   time.Time
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	return newTestEnvWith(t, true)
}

func newTestEnvWith(t *testing.T, withWebhook bool) *testEnv {
	t.Helper()
	loc, _ := time.LoadLocation("Asia/Shanghai")
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, loc)
	if withWebhook {
		err := st.SetChatWebhook(context.Background(), "chat-1",
			"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=test-key", "u1", now)
		if err != nil {
			t.Fatalf("写入群 Webhook 失败: %v", err)
		}
	}
	svc := New(st, nil, nil, "")
	svc.now = func() time.Time { return now }
	t.Cleanup(func() { _ = st.Close() })
	return &testEnv{t: t, svc: svc, store: st, now: now}
}

func (e *testEnv) text(user, content string) Outbound {
	e.seq++
	return e.handle(&wecom.Inbound{
		MsgType: "text", Content: content, ChatID: "chat-1",
		FromUserName: user, MsgID: fmt.Sprintf("m%d", e.seq),
	})
}

func (e *testEnv) action(user, key string) Outbound {
	e.seq++
	return e.handle(&wecom.Inbound{
		MsgType: "event", Event: "template_card_event", EventKey: key, ChatID: "chat-1",
		FromUserName: user, MsgID: fmt.Sprintf("m%d", e.seq),
	})
}

func (e *testEnv) handle(msg *wecom.Inbound) Outbound {
	out, err := e.svc.Handle(context.Background(), msg)
	if err != nil {
		e.t.Fatalf("处理消息失败: %v", err)
	}
	return out
}

func (e *testEnv) createProject(user string) domain.Project {
	e.t.Helper()
	e.text(user, "创建项目")
	e.action(user, "tpl:light")
	e.text(user, "测试项目")
	e.action(user, "create:start:0")
	for i := 0; i < 4; i++ {
		e.text(user, "u1")
		e.text(user, "明天")
	}
	e.action(user, "create:confirm")

	projects, err := e.store.ListProjectsByChat(context.Background(), "chat-1")
	if err != nil || len(projects) != 1 {
		e.t.Fatalf("项目创建失败: %v %d", err, len(projects))
	}
	return projects[0]
}

func TestAdoptInProgressProject(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()

	e.text("u1", "创建项目")
	e.action("u1", "tpl:standard-dev")
	e.text("u1", "存量项目")
	out := e.action("u1", "create:start:3")
	if len(out.Cards) != 1 {
		t.Fatalf("选择起点后应进入负责人配置，实际卡片 %d 张", len(out.Cards))
	}
	for i := 0; i < 6; i++ {
		e.text("u1", "u1")
		e.text("u1", "明天")
	}
	e.action("u1", "create:confirm")

	projects, err := e.store.ListProjectsByChat(ctx, "chat-1")
	if err != nil || len(projects) != 1 {
		t.Fatalf("项目创建失败: %v %d", err, len(projects))
	}
	nodes, _ := e.store.ListNodes(ctx, projects[0].ID)
	if len(nodes) != 9 {
		t.Fatalf("标准模板应有 9 个节点，实际 %d", len(nodes))
	}
	for i, n := range nodes {
		if i < 3 {
			if n.Status != domain.NodeApproved {
				t.Fatalf("前序节点应为已完成: %+v", n)
			}
			if n.OwnerUserID != "-" || !strings.Contains(n.SubmissionText, "存量项目") {
				t.Fatalf("存量接入留痕不完整: %+v", n)
			}
			continue
		}
		if n.Status != domain.NodePending || n.OwnerUserID != "u1" {
			t.Fatalf("当前及后续节点应待处理: %+v", n)
		}
	}
	progress := domain.BuildProgress(nodes, e.now)
	if progress.Approved != 3 || progress.Total != 9 {
		t.Fatalf("进度应按已完成 3/9 计算: %+v", progress)
	}
}

func TestCreateProjectWizard(t *testing.T) {
	e := newTestEnv(t)
	p := e.createProject("u1")

	nodes, err := e.store.ListNodes(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 4 {
		t.Fatalf("轻量模板应有 4 个节点，实际 %d", len(nodes))
	}
	for _, n := range nodes {
		if n.OwnerUserID != "u1" || n.Status != domain.NodePending {
			t.Fatalf("节点配置错误: %+v", n)
		}
		if n.DueAt.Format("2006-01-02") != "2026-11-27" {
			t.Fatalf("截止日期错误: %s", n.DueAt)
		}
	}
}

func TestSubmitAndApprove(t *testing.T) {
	e := newTestEnv(t)
	p := e.createProject("u1")
	ctx := context.Background()
	nodes, _ := e.store.ListNodes(ctx, p.ID)
	nodeID := nodes[0].ID

	out := e.action("u1", fmt.Sprintf("node:submit:%d", nodeID))
	if len(out.Cards) != 1 {
		t.Fatal("提交操作应返回输入卡片")
	}
	e.text("u1", "https://doc.example/prd")

	n, _ := e.store.GetNode(ctx, nodeID)
	if n.Status != domain.NodeSubmitted {
		t.Fatalf("提交后状态应为 submitted，实际 %s", n.Status)
	}

	// 非项目负责人不能验收。
	out = e.action("u2", fmt.Sprintf("node:approve:%d", nodeID))
	if !strings.Contains(out.ReplyText, "只有项目负责人") {
		t.Fatalf("越权验收未被拦截: %s", out.ReplyText)
	}

	e.action("u1", fmt.Sprintf("node:approve:%d", nodeID))
	n, _ = e.store.GetNode(ctx, nodeID)
	if n.Status != domain.NodeApproved {
		t.Fatalf("验收后状态应为 approved，实际 %s", n.Status)
	}

	jobs, err := e.store.DueJobs(ctx, e.now.Add(time.Hour), 20)
	if err != nil {
		t.Fatal(err)
	}
	var hasReview, hasResult bool
	for _, j := range jobs {
		switch j.Kind {
		case store.JobReviewRequest:
			hasReview = true
		case store.JobReviewResult:
			hasResult = true
		}
	}
	if !hasReview || !hasResult {
		t.Fatalf("应生成待验收与验收结果通知，实际 %+v", jobs)
	}
}

func TestRejectFlow(t *testing.T) {
	e := newTestEnv(t)
	p := e.createProject("u1")
	ctx := context.Background()
	nodes, _ := e.store.ListNodes(ctx, p.ID)
	nodeID := nodes[0].ID

	e.action("u1", fmt.Sprintf("node:submit:%d", nodeID))
	e.text("u1", "https://doc")
	e.action("u1", fmt.Sprintf("node:reject:%d", nodeID))
	e.text("u1", "缺少验收标准")

	n, _ := e.store.GetNode(ctx, nodeID)
	if n.Status != domain.NodePending || n.RejectReason != "缺少验收标准" {
		t.Fatalf("驳回结果错误: %+v", n)
	}

	jobs, _ := e.store.DueJobs(ctx, e.now.Add(time.Hour), 20)
	var hasRejectResult bool
	for _, j := range jobs {
		if j.Kind == store.JobReviewResult && j.NodeID == nodeID {
			hasRejectResult = true
		}
	}
	if !hasRejectResult {
		t.Fatal("驳回后应生成结果通知")
	}
}

func TestEventDedup(t *testing.T) {
	e := newTestEnv(t)
	msg := &wecom.Inbound{
		MsgType: "text", Content: "菜单", ChatID: "chat-1",
		FromUserName: "u1", MsgID: "same-id",
	}
	first := e.handle(msg)
	second := e.handle(msg)
	if len(first.Cards) == 0 {
		t.Fatal("首次应返回菜单卡片")
	}
	if second.ReplyText != "" || len(second.Cards) != 0 {
		t.Fatalf("重复事件不应重复处理: %+v", second)
	}
}

func TestOwnerAndDueChange(t *testing.T) {
	e := newTestEnv(t)
	p := e.createProject("u1")
	ctx := context.Background()
	nodes, _ := e.store.ListNodes(ctx, p.ID)
	nodeID := nodes[0].ID

	e.action("u1", fmt.Sprintf("node:owner:%d", nodeID))
	e.text("u1", "u9")
	n, _ := e.store.GetNode(ctx, nodeID)
	if n.OwnerUserID != "u9" {
		t.Fatalf("负责人未更新: %s", n.OwnerUserID)
	}

	e.action("u1", fmt.Sprintf("node:due:%d", nodeID))
	e.text("u1", "2026-12-10")
	n, _ = e.store.GetNode(ctx, nodeID)
	if n.DueAt.Format("2006-01-02") != "2026-12-10" {
		t.Fatalf("截止时间未更新: %s", n.DueAt)
	}
}

func TestExtensionFlow(t *testing.T) {
	e := newTestEnv(t)
	p := e.createProject("u1")
	ctx := context.Background()
	nodes, _ := e.store.ListNodes(ctx, p.ID)
	nodeID := nodes[0].ID
	oldDue := nodes[0].DueAt.Format("2006-01-02")

	out := e.action("u2", fmt.Sprintf("node:extend:%d", nodeID))
	if !strings.Contains(out.ReplyText, "只有节点负责人") {
		t.Fatalf("非负责人不应能申请延期: %s", out.ReplyText)
	}

	e.action("u1", fmt.Sprintf("node:extend:%d", nodeID))
	out = e.text("u1", oldDue)
	if !strings.Contains(out.ReplyText, "需晚于") {
		t.Fatalf("原截止日期不应被接受: %s", out.ReplyText)
	}
	e.text("u1", "2026-12-15")
	out = e.text("u1", "等待第三方接口联调")
	if !strings.Contains(out.ReplyText, "已记录") {
		t.Fatalf("延期失败: %s", out.ReplyText)
	}

	n, _ := e.store.GetNode(ctx, nodeID)
	if n.DueAt.Format("2006-01-02") != "2026-12-15" {
		t.Fatalf("截止时间未更新: %s", n.DueAt)
	}
	exts, err := e.store.ListNodeExtensions(ctx, nodeID)
	if err != nil || len(exts) != 1 {
		t.Fatalf("延期记录错误: %v %d", err, len(exts))
	}
	if exts[0].Reason != "等待第三方接口联调" || exts[0].OldDueAt.Format("2006-01-02") != oldDue ||
		exts[0].NewDueAt.Format("2006-01-02") != "2026-12-15" {
		t.Fatalf("延期留痕内容错误: %+v", exts[0])
	}

	out = e.action("u1", fmt.Sprintf("node:%d", nodeID))
	if len(out.Cards) != 1 {
		t.Fatal("应返回节点卡片")
	}
	var hasCount, hasReason bool
	for _, row := range out.Cards[0].HorizontalList {
		if row.KeyName == "延期记录" {
			hasCount = true
			hasReason = strings.Contains(row.Value, "等待第三方接口联调")
		}
	}
	if !hasCount || !hasReason {
		t.Fatalf("节点卡片未展示延期留痕: %+v", out.Cards[0].HorizontalList)
	}

	jobs, _ := e.store.DueJobs(ctx, e.now.Add(time.Hour), 20)
	var hasExtension bool
	for _, j := range jobs {
		if j.Kind == store.JobExtension && j.NodeID == nodeID {
			hasExtension = true
		}
	}
	if !hasExtension {
		t.Fatal("延期后应生成通知任务")
	}
}

func TestWebhookConfiguration(t *testing.T) {
	e := newTestEnvWith(t, false)
	ctx := context.Background()

	// 未配置时，普通指令应给出配置指引。
	out := e.text("u1", "菜单")
	if !strings.Contains(out.ReplyText, "还没有配置消息发送通道") {
		t.Fatalf("未配置时未给出指引: %s", out.ReplyText)
	}

	// 非企微官方地址不接受。
	out = e.text("u1", "https://example.com/hook")
	if !strings.Contains(out.ReplyText, "还没有配置消息发送通道") {
		t.Fatalf("非法地址不应被保存: %s", out.ReplyText)
	}

	url := "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abc123"
	out = e.text("u1", url)
	if !strings.Contains(out.ReplyText, "已配置完成") {
		t.Fatalf("配置失败: %s", out.ReplyText)
	}
	saved, ok, err := e.store.GetChatWebhook(ctx, "chat-1")
	if err != nil || !ok || saved != url {
		t.Fatalf("Webhook 未保存: %v %v %s", err, ok, saved)
	}

	// 配置后恢复正常交互。
	out = e.text("u1", "菜单")
	if len(out.Cards) != 1 {
		t.Fatalf("配置后应返回菜单卡片，实际 %+v", out)
	}
	out = e.text("u1", "配置")
	if !strings.Contains(out.ReplyText, "已配置发送通道") {
		t.Fatalf("配置查询结果错误: %s", out.ReplyText)
	}
}
