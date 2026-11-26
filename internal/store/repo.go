package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/kuber623/project-manage-bot/internal/domain"
)

var ErrNotFound = errors.New("记录不存在")

// CreateProject 在单个事务内写入项目和节点。
func (s *Store) CreateProject(ctx context.Context, p *domain.Project, nodes []domain.Node) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx,
		`INSERT INTO projects (name, template_key, chat_id, owner_userid, status, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		p.Name, p.TemplateKey, p.ChatID, p.OwnerUserID, p.Status, formatTime(p.CreatedAt))
	if err != nil {
		return fmt.Errorf("写入项目失败: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	p.ID = id

	for i := range nodes {
		n := &nodes[i]
		n.ProjectID = id
		n.Seq = i + 1
		res, err := tx.ExecContext(ctx,
			`INSERT INTO nodes (project_id, seq, name, deliverable_hint, owner_userid, due_at, status, submission_text, reject_reason, reviewed_by, reviewed_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			n.ProjectID, n.Seq, n.Name, n.DeliverableHint, n.OwnerUserID, formatTime(n.DueAt), n.Status,
			n.SubmissionText, n.RejectReason, n.ReviewedBy, nullableTime(n.ReviewedAt), formatTime(n.UpdatedAt))
		if err != nil {
			return fmt.Errorf("写入节点失败: %w", err)
		}
		nodeID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		n.ID = nodeID
	}
	return tx.Commit()
}

func (s *Store) GetProject(ctx context.Context, id int64) (domain.Project, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, name, template_key, chat_id, owner_userid, status, created_at FROM projects WHERE id = ?`, id)
	return scanProject(row)
}

func (s *Store) ListActiveProjects(ctx context.Context) ([]domain.Project, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, template_key, chat_id, owner_userid, status, created_at FROM projects WHERE status = ? ORDER BY id`,
		domain.ProjectActive)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanProjects(rows)
}

func (s *Store) ListProjectsByChat(ctx context.Context, chatID string) ([]domain.Project, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, template_key, chat_id, owner_userid, status, created_at FROM projects WHERE chat_id = ? AND status = ? ORDER BY id`,
		chatID, domain.ProjectActive)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanProjects(rows)
}

func (s *Store) ListNodes(ctx context.Context, projectID int64) ([]domain.Node, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, project_id, seq, name, deliverable_hint, owner_userid, due_at, status, submission_text, reject_reason, reviewed_by, reviewed_at, updated_at
		 FROM nodes WHERE project_id = ? ORDER BY seq`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNodes(rows)
}

func (s *Store) GetNode(ctx context.Context, id int64) (domain.Node, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, project_id, seq, name, deliverable_hint, owner_userid, due_at, status, submission_text, reject_reason, reviewed_by, reviewed_at, updated_at
		 FROM nodes WHERE id = ?`, id)
	return scanNode(row)
}

func (s *Store) UpdateNode(ctx context.Context, n domain.Node) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE nodes SET owner_userid = ?, due_at = ?, status = ?, submission_text = ?, reject_reason = ?, reviewed_by = ?, reviewed_at = ?, updated_at = ?
		 WHERE id = ?`,
		n.OwnerUserID, formatTime(n.DueAt), n.Status, n.SubmissionText, n.RejectReason, n.ReviewedBy,
		nullableTime(n.ReviewedAt), formatTime(n.UpdatedAt), n.ID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// ApplyExtension 在同一事务内更新节点截止时间并写入延期记录。
func (s *Store) ApplyExtension(ctx context.Context, n domain.Node, e domain.Extension) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx,
		`UPDATE nodes SET due_at = ?, updated_at = ? WHERE id = ?`,
		formatTime(n.DueAt), formatTime(n.UpdatedAt), n.ID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO node_extensions (node_id, old_due_at, new_due_at, reason, requested_by, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		e.NodeID, formatTime(e.OldDueAt), formatTime(e.NewDueAt), e.Reason, e.RequestedBy, formatTime(e.CreatedAt)); err != nil {
		return err
	}
	return tx.Commit()
}

// ListNodeExtensions 按发生顺序返回节点的延期记录。
func (s *Store) ListNodeExtensions(ctx context.Context, nodeID int64) ([]domain.Extension, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, node_id, old_due_at, new_due_at, reason, requested_by, created_at
		 FROM node_extensions WHERE node_id = ? ORDER BY id`, nodeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Extension
	for rows.Next() {
		var e domain.Extension
		var oldDue, newDue, created string
		if err := rows.Scan(&e.ID, &e.NodeID, &oldDue, &newDue, &e.Reason, &e.RequestedBy, &created); err != nil {
			return nil, err
		}
		if e.OldDueAt, err = parseTime(oldDue); err != nil {
			return nil, err
		}
		if e.NewDueAt, err = parseTime(newDue); err != nil {
			return nil, err
		}
		if e.CreatedAt, err = parseTime(created); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) ListNodeByOwner(ctx context.Context, userID string) ([]domain.Node, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT n.id, n.project_id, n.seq, n.name, n.deliverable_hint, n.owner_userid, n.due_at, n.status, n.submission_text, n.reject_reason, n.reviewed_by, n.reviewed_at, n.updated_at
		 FROM nodes n JOIN projects p ON p.id = n.project_id
		 WHERE n.owner_userid = ? AND p.status = ? AND n.status <> ?
		 ORDER BY n.due_at`, userID, domain.ProjectActive, domain.NodeApproved)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNodes(rows)
}

func (s *Store) ListOpenNodes(ctx context.Context) ([]domain.Node, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT n.id, n.project_id, n.seq, n.name, n.deliverable_hint, n.owner_userid, n.due_at, n.status, n.submission_text, n.reject_reason, n.reviewed_by, n.reviewed_at, n.updated_at
		 FROM nodes n JOIN projects p ON p.id = n.project_id
		 WHERE p.status = ? AND n.status <> ?
		 ORDER BY n.due_at`, domain.ProjectActive, domain.NodeApproved)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNodes(rows)
}

func (s *Store) HasEvent(ctx context.Context, msgID string) (bool, error) {
	var exists int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM inbound_events WHERE msg_id = ?`, msgID).Scan(&exists)
	if err != nil {
		return false, err
	}
	return exists > 0, nil
}

// MarkEventSeen 记录已消费事件，主键去重；返回 false 表示事件已处理过。
func (s *Store) MarkEventSeen(ctx context.Context, msgID string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO inbound_events (msg_id, received_at) VALUES (?, ?)`, msgID, formatTime(time.Now()))
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

type WizardSession struct {
	ChatID    string
	UserID    string
	Step      string
	DraftJSON string
	ExpiresAt time.Time
}

func (s *Store) SaveWizard(ctx context.Context, w WizardSession) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO wizard_sessions (chat_id, user_id, step, draft_json, expires_at) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(chat_id, user_id) DO UPDATE SET step = excluded.step, draft_json = excluded.draft_json, expires_at = excluded.expires_at`,
		w.ChatID, w.UserID, w.Step, w.DraftJSON, formatTime(w.ExpiresAt))
	return err
}

func (s *Store) GetWizard(ctx context.Context, chatID, userID string) (WizardSession, bool, error) {
	var w WizardSession
	var expires string
	err := s.db.QueryRowContext(ctx,
		`SELECT chat_id, user_id, step, draft_json, expires_at FROM wizard_sessions WHERE chat_id = ? AND user_id = ?`,
		chatID, userID).Scan(&w.ChatID, &w.UserID, &w.Step, &w.DraftJSON, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return WizardSession{}, false, nil
	}
	if err != nil {
		return WizardSession{}, false, err
	}
	w.ExpiresAt, err = parseTime(expires)
	if err != nil {
		return WizardSession{}, false, err
	}
	return w, true, nil
}

func (s *Store) DeleteWizard(ctx context.Context, chatID, userID string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM wizard_sessions WHERE chat_id = ? AND user_id = ?`, chatID, userID)
	return err
}

type Job struct {
	ID          int64
	Kind        string
	ProjectID   int64
	NodeID      int64
	BizDate     string
	Status      string
	RetryCount  int
	NextRetryAt time.Time
	LastError   string
	CreatedAt   time.Time
}

const (
	JobPending = "pending"
	JobSent    = "sent"
	JobFailed  = "failed"
)

// EnqueueJob 写入任务；按 kind+project+node+日期唯一，重复入队返回 false。
func (s *Store) EnqueueJob(ctx context.Context, kind string, projectID, nodeID int64, bizDate string, now time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO notification_jobs (kind, project_id, node_id, biz_date, status, retry_count, next_retry_at, created_at)
		 VALUES (?, ?, ?, ?, ?, 0, ?, ?)`,
		kind, projectID, nodeID, bizDate, JobPending, formatTime(now), formatTime(now))
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

func (s *Store) DueJobs(ctx context.Context, now time.Time, limit int) ([]Job, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, kind, project_id, node_id, biz_date, status, retry_count, next_retry_at, last_error, created_at
		 FROM notification_jobs WHERE status = ? AND next_retry_at <= ? ORDER BY id LIMIT ?`,
		JobPending, formatTime(now), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []Job
	for rows.Next() {
		var j Job
		var nextRetry, created string
		if err := rows.Scan(&j.ID, &j.Kind, &j.ProjectID, &j.NodeID, &j.BizDate, &j.Status, &j.RetryCount, &nextRetry, &j.LastError, &created); err != nil {
			return nil, err
		}
		if j.NextRetryAt, err = parseTime(nextRetry); err != nil {
			return nil, err
		}
		if j.CreatedAt, err = parseTime(created); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

func (s *Store) MarkJobSent(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE notification_jobs SET status = ? WHERE id = ?`, JobSent, id)
	return err
}

// MarkJobFailed 记录失败，达到重试上限后置为 failed。
func (s *Store) MarkJobFailed(ctx context.Context, id int64, errMsg string, nextRetry time.Time, maxRetry int) error {
	var retry int
	if err := s.db.QueryRowContext(ctx, `SELECT retry_count FROM notification_jobs WHERE id = ?`, id).Scan(&retry); err != nil {
		return err
	}
	retry++
	status := JobPending
	if retry >= maxRetry {
		status = JobFailed
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE notification_jobs SET status = ?, retry_count = ?, next_retry_at = ?, last_error = ? WHERE id = ?`,
		status, retry, formatTime(nextRetry), errMsg, id)
	return err
}

func (s *Store) AppendAudit(ctx context.Context, actor, action, target, detail string, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO audit_logs (actor_userid, action, target, detail, created_at) VALUES (?, ?, ?, ?, ?)`,
		actor, action, target, detail, formatTime(now))
	return err
}

func (s *Store) SetChatWebhook(ctx context.Context, chatID, webhookURL, userID string, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_settings (chat_id, webhook_url, updated_by, updated_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(chat_id) DO UPDATE SET webhook_url = excluded.webhook_url, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		chatID, webhookURL, userID, formatTime(now))
	return err
}

func (s *Store) GetChatWebhook(ctx context.Context, chatID string) (string, bool, error) {
	var url string
	err := s.db.QueryRowContext(ctx,
		`SELECT webhook_url FROM chat_settings WHERE chat_id = ?`, chatID).Scan(&url)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return url, true, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanProject(row scanner) (domain.Project, error) {
	var p domain.Project
	var created string
	err := row.Scan(&p.ID, &p.Name, &p.TemplateKey, &p.ChatID, &p.OwnerUserID, &p.Status, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Project{}, ErrNotFound
	}
	if err != nil {
		return domain.Project{}, err
	}
	p.CreatedAt, err = parseTime(created)
	if err != nil {
		return domain.Project{}, err
	}
	return p, nil
}

func scanProjects(rows *sql.Rows) ([]domain.Project, error) {
	var out []domain.Project
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func scanNode(row scanner) (domain.Node, error) {
	var n domain.Node
	var due, updated string
	var reviewedAt sql.NullString
	err := row.Scan(&n.ID, &n.ProjectID, &n.Seq, &n.Name, &n.DeliverableHint, &n.OwnerUserID, &due, &n.Status,
		&n.SubmissionText, &n.RejectReason, &n.ReviewedBy, &reviewedAt, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Node{}, ErrNotFound
	}
	if err != nil {
		return domain.Node{}, err
	}
	if n.DueAt, err = parseTime(due); err != nil {
		return domain.Node{}, err
	}
	if n.UpdatedAt, err = parseTime(updated); err != nil {
		return domain.Node{}, err
	}
	if n.ReviewedAt, err = parseNullTime(reviewedAt); err != nil {
		return domain.Node{}, err
	}
	return n, nil
}

func scanNodes(rows *sql.Rows) ([]domain.Node, error) {
	var out []domain.Node
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
