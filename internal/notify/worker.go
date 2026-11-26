package notify

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/kuber623/project-manage-bot/internal/domain"
	"github.com/kuber623/project-manage-bot/internal/store"
	"github.com/kuber623/project-manage-bot/internal/wecom"
)

// Worker 负责定时生成并发送进度、预警、催办与事件通知。
type Worker struct {
	store    *store.Store
	sender   wecom.Sender
	log      *slog.Logger
	digest   string
	maxRetry int
	backoff  []time.Duration
	now      func() time.Time
}

// New 创建通知 Worker，digest 形如 "10:00"。
func New(st *store.Store, sender wecom.Sender, log *slog.Logger, digest string) *Worker {
	return &Worker{
		store:    st,
		sender:   sender,
		log:      log,
		digest:   digest,
		maxRetry: 5,
		backoff:  []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 4 * time.Hour},
		now:      time.Now,
	}
}

func (w *Worker) Run(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	w.Tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.Tick(ctx)
		}
	}
}

// Tick 执行一轮调度与发送。
func (w *Worker) Tick(ctx context.Context) {
	if err := w.schedule(ctx); err != nil {
		w.log.Error("生成通知任务失败", "err", err)
	}
	if err := w.flush(ctx); err != nil {
		w.log.Error("发送通知失败", "err", err)
	}
}

func (w *Worker) schedule(ctx context.Context) error {
	now := w.now()
	if !w.pastDigest(now) {
		return nil
	}
	today := now.Format("2006-01-02")

	projects, err := w.store.ListActiveProjects(ctx)
	if err != nil {
		return err
	}
	for _, p := range projects {
		if _, err := w.store.EnqueueJob(ctx, store.JobDigest, p.ID, 0, today, now); err != nil {
			return err
		}
	}

	nodes, err := w.store.ListOpenNodes(ctx)
	if err != nil {
		return err
	}
	workday := domain.IsWorkday(now)
	for _, n := range nodes {
		if n.DueSoon(now) {
			if _, err := w.store.EnqueueJob(ctx, store.JobDueSoon, n.ProjectID, n.ID, today, now); err != nil {
				return err
			}
		}
		if workday && n.IsOverdue(now) {
			if _, err := w.store.EnqueueJob(ctx, store.JobOverdue, n.ProjectID, n.ID, today, now); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *Worker) pastDigest(now time.Time) bool {
	parts := strings.Split(w.digest, ":")
	if len(parts) != 2 {
		return true
	}
	hour, err1 := strconv.Atoi(parts[0])
	minute, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return true
	}
	return now.Hour()*60+now.Minute() >= hour*60+minute
}

func (w *Worker) flush(ctx context.Context) error {
	jobs, err := w.store.DueJobs(ctx, w.now(), 50)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		chatID, text, mentions, skip, err := w.buildMessage(ctx, job)
		if err != nil {
			w.fail(ctx, job, err)
			continue
		}
		if skip {
			_ = w.store.MarkJobSent(ctx, job.ID)
			continue
		}
		if err := w.sender.SendText(ctx, chatID, text, mentions); err != nil {
			w.fail(ctx, job, err)
			continue
		}
		if err := w.store.MarkJobSent(ctx, job.ID); err != nil {
			w.log.Error("更新任务状态失败", "job", job.ID, "err", err)
		}
	}
	return nil
}

func (w *Worker) fail(ctx context.Context, job store.Job, cause error) {
	delay := w.backoff[min(job.RetryCount, len(w.backoff)-1)]
	w.log.Warn("通知发送失败", "job", job.ID, "kind", job.Kind, "err", cause, "retry_in", delay)
	if err := w.store.MarkJobFailed(ctx, job.ID, cause.Error(), w.now().Add(delay), w.maxRetry); err != nil {
		w.log.Error("记录通知失败状态失败", "job", job.ID, "err", err)
	}
}

func (w *Worker) buildMessage(ctx context.Context, job store.Job) (string, string, []string, bool, error) {
	p, err := w.store.GetProject(ctx, job.ProjectID)
	if err != nil {
		return "", "", nil, true, nil
	}
	if p.Status != domain.ProjectActive {
		return "", "", nil, true, nil
	}

	if job.Kind == store.JobDigest {
		nodes, err := w.store.ListNodes(ctx, p.ID)
		if err != nil {
			return "", "", nil, false, err
		}
		return p.ChatID, digestText(p, nodes, w.now()), overdueOwners(nodes, w.now()), false, nil
	}

	n, err := w.store.GetNode(ctx, job.NodeID)
	if err != nil {
		return "", "", nil, true, nil
	}
	now := w.now()
	switch job.Kind {
	case store.JobDueSoon:
		if n.Status == domain.NodeApproved {
			return "", "", nil, true, nil
		}
		text := fmt.Sprintf("【截止提醒】项目「%s」节点「%s」将于明天（%s）截止，请及时提交交付物。",
			p.Name, n.Name, n.DueAt.Format("2006-01-02"))
		return p.ChatID, text, []string{n.OwnerUserID}, false, nil

	case store.JobOverdue:
		if n.Status == domain.NodeApproved {
			return "", "", nil, true, nil
		}
		days := int(now.Sub(n.DueAt).Hours()/24) + 1
		text := fmt.Sprintf("【逾期提醒】项目「%s」节点「%s」已逾期 %d 天（截止 %s），请尽快提交交付物。",
			p.Name, n.Name, days, n.DueAt.Format("2006-01-02"))
		return p.ChatID, text, []string{n.OwnerUserID}, false, nil

	case store.JobReviewRequest:
		if n.Status != domain.NodeSubmitted {
			return "", "", nil, true, nil
		}
		text := fmt.Sprintf("【待验收】项目「%s」节点「%s」已提交交付物，请项目负责人验收。\n交付物：%s",
			p.Name, n.Name, truncate(n.SubmissionText, 120))
		return p.ChatID, text, []string{p.OwnerUserID}, false, nil

	case store.JobReviewResult:
		switch n.Status {
		case domain.NodeApproved:
			text := fmt.Sprintf("【验收通过】项目「%s」节点「%s」已通过验收。", p.Name, n.Name)
			return p.ChatID, text, []string{n.OwnerUserID}, false, nil
		case domain.NodePending:
			text := fmt.Sprintf("【交付物被驳回】项目「%s」节点「%s」\n原因：%s\n请修改后重新提交。",
				p.Name, n.Name, n.RejectReason)
			return p.ChatID, text, []string{n.OwnerUserID}, false, nil
		default:
			return "", "", nil, true, nil
		}

	case store.JobDueChanged:
		text := fmt.Sprintf("【截止时间变更】项目「%s」节点「%s」截止时间调整为 %s。",
			p.Name, n.Name, n.DueAt.Format("2006-01-02"))
		return p.ChatID, text, []string{n.OwnerUserID}, false, nil

	case store.JobOwnerChanged:
		text := fmt.Sprintf("【负责人变更】你已被设为项目「%s」节点「%s」的负责人，截止 %s，请按时提交交付物。",
			p.Name, n.Name, n.DueAt.Format("2006-01-02"))
		return p.ChatID, text, []string{n.OwnerUserID}, false, nil

	case store.JobExtension:
		if n.Status == domain.NodeApproved {
			return "", "", nil, true, nil
		}
		reason := ""
		if exts, err := w.store.ListNodeExtensions(ctx, n.ID); err == nil && len(exts) > 0 {
			reason = exts[len(exts)-1].Reason
		}
		text := fmt.Sprintf("【节点延期】项目「%s」节点「%s」截止时间推迟到 %s。\n原因：%s",
			p.Name, n.Name, n.DueAt.Format("2006-01-02"), reason)
		return p.ChatID, text, []string{p.OwnerUserID}, false, nil
	}
	return "", "", nil, true, nil
}

func digestText(p domain.Project, nodes []domain.Node, now time.Time) string {
	prog := domain.BuildProgress(nodes, now)
	var b strings.Builder
	fmt.Fprintf(&b, "【项目进度】%s\n%s\n", p.Name, prog.String())
	for _, n := range nodes {
		status := domain.StatusLabel(n.Status)
		if n.IsOverdue(now) {
			status += "（逾期）"
		}
		fmt.Fprintf(&b, "%d. %s｜%s｜截止 %s｜%s\n", n.Seq, n.Name, n.OwnerUserID, n.DueAt.Format("01-02"), status)
	}
	if prog.Overdue > 0 {
		b.WriteString("请逾期节点负责人尽快处理。")
	}
	return truncate(b.String(), 1900)
}

func overdueOwners(nodes []domain.Node, now time.Time) []string {
	seen := make(map[string]bool)
	var out []string
	for _, n := range nodes {
		if !n.IsOverdue(now) || seen[n.OwnerUserID] {
			continue
		}
		seen[n.OwnerUserID] = true
		out = append(out, n.OwnerUserID)
	}
	return out
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}
