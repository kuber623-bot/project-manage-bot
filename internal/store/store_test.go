package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuber623/project-manage-bot/internal/domain"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestCreateProjectAndNodes(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	now := time.Now()

	p := domain.Project{
		Name: "测试项目", TemplateKey: "light", ChatID: "chat-1",
		OwnerUserID: "u1", Status: domain.ProjectActive, CreatedAt: now,
	}
	nodes := []domain.Node{
		{Name: "需求确认", OwnerUserID: "u2", DueAt: now.Add(24 * time.Hour), Status: domain.NodePending, UpdatedAt: now},
		{Name: "方案设计", OwnerUserID: "u3", DueAt: now.Add(48 * time.Hour), Status: domain.NodePending, UpdatedAt: now},
	}
	if err := s.CreateProject(ctx, &p, nodes); err != nil {
		t.Fatalf("创建项目失败: %v", err)
	}
	if p.ID == 0 {
		t.Fatal("项目 ID 未回填")
	}

	got, err := s.ListNodes(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Seq != 1 || got[1].Seq != 2 {
		t.Fatalf("节点顺序错误: %+v", got)
	}

	got[0].Status = domain.NodeSubmitted
	got[0].SubmissionText = "https://doc/1"
	got[0].UpdatedAt = now
	if err := s.UpdateNode(ctx, got[0]); err != nil {
		t.Fatalf("更新节点失败: %v", err)
	}
	reloaded, err := s.GetNode(ctx, got[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Status != domain.NodeSubmitted || reloaded.SubmissionText != "https://doc/1" {
		t.Fatalf("节点更新未生效: %+v", reloaded)
	}

	open, err := s.ListOpenNodes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 2 {
		t.Fatalf("未完成节点数应为 2，实际 %d", len(open))
	}

	owned, err := s.ListNodeByOwner(ctx, "u2")
	if err != nil {
		t.Fatal(err)
	}
	if len(owned) != 1 {
		t.Fatalf("u2 的节点数应为 1，实际 %d", len(owned))
	}

	projects, err := s.ListProjectsByChat(ctx, "chat-1")
	if err != nil || len(projects) != 1 {
		t.Fatalf("按群查询项目失败: %v %d", err, len(projects))
	}
}

func TestJobEnqueueDedupeAndRetry(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	now := time.Now()

	created, err := s.EnqueueJob(ctx, JobDigest, 1, 0, "2026-11-26", now)
	if err != nil || !created {
		t.Fatalf("首次入队应成功: %v %v", created, err)
	}
	created, err = s.EnqueueJob(ctx, JobDigest, 1, 0, "2026-11-26", now)
	if err != nil || created {
		t.Fatalf("同类型同日任务不应重复入队: %v %v", created, err)
	}

	jobs, err := s.DueJobs(ctx, now.Add(time.Minute), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("到期任务数应为 1: %v %d", err, len(jobs))
	}
	if err := s.MarkJobSent(ctx, jobs[0].ID); err != nil {
		t.Fatal(err)
	}
	jobs, _ = s.DueJobs(ctx, now.Add(time.Minute), 10)
	if len(jobs) != 0 {
		t.Fatalf("已发送任务不应再次返回，实际 %d", len(jobs))
	}

	created, _ = s.EnqueueJob(ctx, JobOverdue, 1, 2, "2026-11-26", now)
	if !created {
		t.Fatal("逾期任务入队失败")
	}
	jobs, _ = s.DueJobs(ctx, now.Add(time.Minute), 10)
	if len(jobs) != 1 {
		t.Fatalf("应有一个待发送任务，实际 %d", len(jobs))
	}
	if err := s.MarkJobFailed(ctx, jobs[0].ID, "network", now.Add(5*time.Minute), 3); err != nil {
		t.Fatal(err)
	}
	if jobs, _ = s.DueJobs(ctx, now.Add(4*time.Minute), 10); len(jobs) != 0 {
		t.Fatal("未到重试时间不应发送")
	}
	if jobs, _ = s.DueJobs(ctx, now.Add(6*time.Minute), 10); len(jobs) != 1 {
		t.Fatal("到达重试时间应重新发送")
	}
}

func TestEventsAndWizard(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	seen, err := s.HasEvent(ctx, "msg-1")
	if err != nil || seen {
		t.Fatalf("事件不应存在: %v %v", seen, err)
	}
	first, err := s.MarkEventSeen(ctx, "msg-1")
	if err != nil || !first {
		t.Fatalf("首次写入应成功: %v %v", first, err)
	}
	seen, _ = s.HasEvent(ctx, "msg-1")
	if !seen {
		t.Fatal("事件应已存在")
	}

	err = s.SaveWizard(ctx, WizardSession{
		ChatID: "c1", UserID: "u1", Step: "create:name",
		DraftJSON: `{"name":"x"}`, ExpiresAt: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	w, ok, err := s.GetWizard(ctx, "c1", "u1")
	if err != nil || !ok || w.Step != "create:name" {
		t.Fatalf("读取向导失败: %v %v %+v", err, ok, w)
	}
	if err := s.DeleteWizard(ctx, "c1", "u1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.GetWizard(ctx, "c1", "u1"); ok {
		t.Fatal("向导应已删除")
	}
}

func TestChatWebhook(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	now := time.Now()

	if _, ok, err := s.GetChatWebhook(ctx, "chat-1"); err != nil || ok {
		t.Fatalf("初始不应有配置: %v %v", err, ok)
	}
	url := "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=first"
	if err := s.SetChatWebhook(ctx, "chat-1", url, "u1", now); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetChatWebhook(ctx, "chat-1")
	if err != nil || !ok || got != url {
		t.Fatalf("读取失败: %v %v %s", err, ok, got)
	}
	updated := "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=second"
	if err := s.SetChatWebhook(ctx, "chat-1", updated, "u2", now); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.GetChatWebhook(ctx, "chat-1"); got != updated {
		t.Fatalf("覆盖失败: %s", got)
	}
}
