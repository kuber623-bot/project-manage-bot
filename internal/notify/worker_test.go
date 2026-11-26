package notify

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kuber623/project-manage-bot/internal/domain"
	"github.com/kuber623/project-manage-bot/internal/store"
	"github.com/kuber623/project-manage-bot/internal/wecom"
)

type sentMessage struct {
	content  string
	mentions []string
}

type fakeSender struct {
	texts []sentMessage
}

func (f *fakeSender) SendText(_ context.Context, _ string, content string, mentions []string) error {
	f.texts = append(f.texts, sentMessage{content: content, mentions: mentions})
	return nil
}

func (f *fakeSender) SendCard(_ context.Context, _ string, _ wecom.Card) error {
	return nil
}

func TestTickSendsDigestAndRemindersOnce(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 11, 26, 10, 5, 0, 0, loc)

	st, err := store.Open(filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	p := domain.Project{
		Name: "测试项目", TemplateKey: "light", ChatID: "chat-1",
		OwnerUserID: "u1", Status: domain.ProjectActive, CreatedAt: now,
	}
	nodes := []domain.Node{
		{Name: "逾期节点", OwnerUserID: "u2", DueAt: now.Add(-24 * time.Hour), Status: domain.NodePending, UpdatedAt: now},
		{Name: "明天截止", OwnerUserID: "u3", DueAt: domain.EndOfDay(now.AddDate(0, 0, 1)), Status: domain.NodePending, UpdatedAt: now},
		{Name: "已完成", OwnerUserID: "u4", DueAt: now.Add(-48 * time.Hour), Status: domain.NodeApproved, UpdatedAt: now},
	}
	if err := st.CreateProject(context.Background(), &p, nodes); err != nil {
		t.Fatal(err)
	}

	sender := &fakeSender{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	w := New(st, sender, logger, "10:00")
	w.now = func() time.Time { return now }

	w.Tick(context.Background())
	if len(sender.texts) != 3 {
		t.Fatalf("应发送 3 条消息（进度、逾期、截止预警），实际 %d", len(sender.texts))
	}

	var digest, overdue, dueSoon bool
	for _, m := range sender.texts {
		switch {
		case strings.Contains(m.content, "【项目进度】"):
			digest = true
			if len(m.mentions) == 0 {
				t.Fatal("进度汇总应 @ 逾期节点负责人")
			}
			if !strings.Contains(m.content, "已完成") {
				t.Fatalf("进度内容缺少节点信息: %s", m.content)
			}
		case strings.Contains(m.content, "【逾期提醒】"):
			overdue = true
			if len(m.mentions) != 1 || m.mentions[0] != "u2" {
				t.Fatalf("逾期提醒应 @ u2，实际 %v", m.mentions)
			}
		case strings.Contains(m.content, "【截止提醒】"):
			dueSoon = true
			if len(m.mentions) != 1 || m.mentions[0] != "u3" {
				t.Fatalf("截止预警应 @ u3，实际 %v", m.mentions)
			}
		}
	}
	if !digest || !overdue || !dueSoon {
		t.Fatalf("通知类型缺失: digest=%v overdue=%v dueSoon=%v", digest, overdue, dueSoon)
	}

	// 同一自然日再次调度不应重复发送。
	w.Tick(context.Background())
	if len(sender.texts) != 3 {
		t.Fatalf("重复调度不应重复发送，实际 %d 条", len(sender.texts))
	}
}

func TestExtensionNotification(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 11, 26, 10, 5, 0, 0, loc)

	st, err := store.Open(filepath.Join(t.TempDir(), "notify3.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ctx := context.Background()
	p := domain.Project{
		Name: "项目", TemplateKey: "light", ChatID: "chat-1",
		OwnerUserID: "u1", Status: domain.ProjectActive, CreatedAt: now,
	}
	nodes := []domain.Node{
		{Name: "PRD", OwnerUserID: "u2", DueAt: domain.EndOfDay(now.AddDate(0, 0, 10)), Status: domain.NodePending, UpdatedAt: now},
	}
	if err := st.CreateProject(ctx, &p, nodes); err != nil {
		t.Fatal(err)
	}
	n, _ := st.GetNode(ctx, 1)
	oldDue := n.DueAt
	newDue := domain.EndOfDay(now.AddDate(0, 0, 15))
	ext := domain.Extension{
		NodeID: n.ID, OldDueAt: oldDue, NewDueAt: newDue,
		Reason: "等待接口联调", RequestedBy: "u2", CreatedAt: now,
	}
	n.DueAt = newDue
	n.UpdatedAt = now
	if err := st.ApplyExtension(ctx, n, ext); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnqueueJob(ctx, store.JobExtension, p.ID, n.ID, now.Format("2006-01-02T15:04:05"), now); err != nil {
		t.Fatal(err)
	}

	sender := &fakeSender{}
	w := New(st, sender, slog.New(slog.NewTextHandler(io.Discard, nil)), "10:00")
	w.now = func() time.Time { return now }
	w.Tick(ctx)

	var found bool
	for _, m := range sender.texts {
		if strings.Contains(m.content, "【节点延期】") {
			found = true
			if !strings.Contains(m.content, "等待接口联调") {
				t.Fatalf("延期通知缺少原因: %s", m.content)
			}
			if len(m.mentions) != 1 || m.mentions[0] != "u1" {
				t.Fatalf("延期通知应 @ 项目负责人，实际 %v", m.mentions)
			}
		}
	}
	if !found {
		t.Fatal("未发送延期通知")
	}
}

func TestSkipStaleReminderAfterApproval(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 11, 26, 10, 5, 0, 0, loc)

	st, err := store.Open(filepath.Join(t.TempDir(), "notify2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	p := domain.Project{
		Name: "项目", TemplateKey: "light", ChatID: "chat-1",
		OwnerUserID: "u1", Status: domain.ProjectActive, CreatedAt: now,
	}
	nodes := []domain.Node{
		{Name: "逾期节点", OwnerUserID: "u2", DueAt: now.Add(-24 * time.Hour), Status: domain.NodePending, UpdatedAt: now},
	}
	if err := st.CreateProject(context.Background(), &p, nodes); err != nil {
		t.Fatal(err)
	}

	// 先入队逾期提醒，随后节点被验收通过，发送时应跳过。
	if _, err := st.EnqueueJob(context.Background(), store.JobOverdue, p.ID, 1, "2026-11-26", now); err != nil {
		t.Fatal(err)
	}
	n, _ := st.GetNode(context.Background(), 1)
	n.Status = domain.NodeApproved
	if err := st.UpdateNode(context.Background(), n); err != nil {
		t.Fatal(err)
	}

	sender := &fakeSender{}
	w := New(st, sender, slog.New(slog.NewTextHandler(io.Discard, nil)), "10:00")
	w.now = func() time.Time { return now }
	w.Tick(context.Background())

	for _, m := range sender.texts {
		if strings.Contains(m.content, "【逾期提醒】") {
			t.Fatalf("节点已验收，不应再发逾期提醒: %s", m.content)
		}
	}
}
