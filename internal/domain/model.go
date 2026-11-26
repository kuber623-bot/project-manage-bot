package domain

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	ProjectActive   = "active"
	ProjectArchived = "archived"
)

type NodeStatus string

const (
	NodePending   NodeStatus = "pending" // 驳回后退回此状态
	NodeSubmitted NodeStatus = "submitted"
	NodeApproved  NodeStatus = "approved"
)

var (
	ErrInvalidTransition = errors.New("节点状态不允许该操作")
	ErrEmptySubmission   = errors.New("交付内容不能为空")
	ErrEmptyRejectReason = errors.New("驳回原因不能为空")
)

type Project struct {
	ID          int64
	Name        string
	TemplateKey string
	ChatID      string
	OwnerUserID string
	Status      string
	CreatedAt   time.Time
}

// Extension 记录一次节点延期，旧、新截止时间与原因用于留痕。
type Extension struct {
	ID          int64
	NodeID      int64
	OldDueAt    time.Time
	NewDueAt    time.Time
	Reason      string
	RequestedBy string
	CreatedAt   time.Time
}

type Node struct {
	ID              int64
	ProjectID       int64
	Seq             int
	Name            string
	DeliverableHint string
	OwnerUserID     string
	DueAt           time.Time
	Status          NodeStatus
	SubmissionText  string
	RejectReason    string
	ReviewedBy      string
	ReviewedAt      *time.Time
	UpdatedAt       time.Time
}

// Submit 仅待处理节点可提交。
func (n *Node) Submit(text string, now time.Time) error {
	if n.Status != NodePending {
		return ErrInvalidTransition
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return ErrEmptySubmission
	}
	n.Status = NodeSubmitted
	n.SubmissionText = text
	n.RejectReason = ""
	n.UpdatedAt = now
	return nil
}

// Approve 仅待验收节点可通过。
func (n *Node) Approve(reviewer string, now time.Time) error {
	if n.Status != NodeSubmitted {
		return ErrInvalidTransition
	}
	n.Status = NodeApproved
	n.ReviewedBy = reviewer
	n.ReviewedAt = &now
	n.UpdatedAt = now
	return nil
}

// Reject 仅待验收节点可驳回，驳回后退回待处理。
func (n *Node) Reject(reviewer, reason string, now time.Time) error {
	if n.Status != NodeSubmitted {
		return ErrInvalidTransition
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return ErrEmptyRejectReason
	}
	n.Status = NodePending
	n.RejectReason = reason
	n.ReviewedBy = reviewer
	n.ReviewedAt = &now
	n.UpdatedAt = now
	return nil
}

// IsOverdue 截止时间已过且未验收通过。
func (n *Node) IsOverdue(now time.Time) bool {
	return n.Status != NodeApproved && now.After(n.DueAt)
}

// DueSoon 截止日期为明天且未验收通过。
func (n *Node) DueSoon(now time.Time) bool {
	if n.Status == NodeApproved {
		return false
	}
	tomorrow := StartOfDay(now).AddDate(0, 0, 1)
	return StartOfDay(n.DueAt).Equal(tomorrow)
}

type Progress struct {
	Total     int
	Approved  int
	Submitted int
	Overdue   int
}

func BuildProgress(nodes []Node, now time.Time) Progress {
	p := Progress{Total: len(nodes)}
	for _, n := range nodes {
		switch n.Status {
		case NodeApproved:
			p.Approved++
		case NodeSubmitted:
			p.Submitted++
		}
		if n.IsOverdue(now) {
			p.Overdue++
		}
	}
	return p
}

func (p Progress) String() string {
	return fmt.Sprintf("%d/%d 已完成（待验收 %d，逾期 %d）", p.Approved, p.Total, p.Submitted, p.Overdue)
}

func StatusLabel(s NodeStatus) string {
	switch s {
	case NodePending:
		return "进行中"
	case NodeSubmitted:
		return "待验收"
	case NodeApproved:
		return "已完成"
	default:
		return string(s)
	}
}

func StartOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func EndOfDay(t time.Time) time.Time {
	return StartOfDay(t).Add(24*time.Hour - time.Second)
}

// IsWorkday 仅按周一至周五判断，不处理法定节假日与调休。
func IsWorkday(t time.Time) bool {
	switch t.Weekday() {
	case time.Saturday, time.Sunday:
		return false
	default:
		return true
	}
}

// ParseDue 解析截止日期，统一落在当天 23:59:59；支持 2026-12-01、12-01、今天、明天、N天后 等格式。
func ParseDue(text string, now time.Time) (time.Time, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return time.Time{}, errors.New("截止时间不能为空")
	}
	today := StartOfDay(now)
	switch text {
	case "今天":
		return EndOfDay(today), nil
	case "明天":
		return EndOfDay(today.AddDate(0, 0, 1)), nil
	case "后天":
		return EndOfDay(today.AddDate(0, 0, 2)), nil
	}
	if before, ok := strings.CutSuffix(text, "天后"); ok {
		n, err := strconv.Atoi(before)
		if err == nil && n >= 0 {
			return EndOfDay(today.AddDate(0, 0, n)), nil
		}
	}
	layouts := []string{"2006-01-02", "2006/01/02", "01-02", "1-2", "01/02"}
	for _, layout := range layouts {
		t, err := time.ParseInLocation(layout, text, now.Location())
		if err != nil {
			continue
		}
		if t.Year() == 0 {
			t = t.AddDate(now.Year(), 0, 0)
			// 未写年份时，如果日期已过去则视为明年。
			if StartOfDay(t).Before(today) {
				t = t.AddDate(1, 0, 0)
			}
		}
		return EndOfDay(t), nil
	}
	return time.Time{}, fmt.Errorf("无法识别日期 %q，请使用 2026-12-01、明天、3天后 等格式", text)
}
