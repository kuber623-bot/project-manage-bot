package domain

import (
	"testing"
	"time"
)

func testNow() time.Time {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	return time.Date(2026, 11, 26, 15, 0, 0, 0, loc)
}

func TestNodeTransitions(t *testing.T) {
	now := testNow()
	n := Node{Status: NodePending, DueAt: now.Add(24 * time.Hour)}

	if err := n.Approve("pm", now); err == nil {
		t.Fatal("待处理节点不应允许直接验收")
	}
	if err := n.Submit("  ", now); err == nil {
		t.Fatal("空交付物不应允许提交")
	}
	if err := n.Submit("https://doc/1", now); err != nil {
		t.Fatalf("提交失败: %v", err)
	}
	if n.Status != NodeSubmitted {
		t.Fatalf("状态应为 submitted，实际 %s", n.Status)
	}
	if err := n.Reject("pm", "", now); err == nil {
		t.Fatal("空驳回原因不应允许驳回")
	}
	if err := n.Reject("pm", "缺少指标", now); err != nil {
		t.Fatalf("驳回失败: %v", err)
	}
	if n.Status != NodePending || n.RejectReason != "缺少指标" {
		t.Fatalf("驳回后状态错误: %+v", n)
	}
	if err := n.Submit("https://doc/2", now); err != nil {
		t.Fatalf("重新提交失败: %v", err)
	}
	if err := n.Approve("pm", now); err != nil {
		t.Fatalf("验收失败: %v", err)
	}
	if err := n.Reject("pm", "再改", now); err == nil {
		t.Fatal("已完成节点不应允许驳回")
	}
}

func TestOverdueAndDueSoon(t *testing.T) {
	now := testNow()

	overdue := Node{Status: NodePending, DueAt: now.Add(-time.Hour)}
	if !overdue.IsOverdue(now) {
		t.Fatal("应判定为逾期")
	}
	done := Node{Status: NodeApproved, DueAt: now.Add(-time.Hour)}
	if done.IsOverdue(now) {
		t.Fatal("已验收节点不应算逾期")
	}

	tomorrow := Node{Status: NodePending, DueAt: EndOfDay(now.AddDate(0, 0, 1))}
	if !tomorrow.DueSoon(now) {
		t.Fatal("明天截止应触发预警")
	}
	afterTomorrow := Node{Status: NodePending, DueAt: EndOfDay(now.AddDate(0, 0, 2))}
	if afterTomorrow.DueSoon(now) {
		t.Fatal("后天截止不应触发预警")
	}
}

func TestBuildProgress(t *testing.T) {
	now := testNow()
	nodes := []Node{
		{Status: NodeApproved, DueAt: now.Add(-time.Hour)},
		{Status: NodeSubmitted, DueAt: now.Add(24 * time.Hour)},
		{Status: NodePending, DueAt: now.Add(-time.Minute)},
	}
	p := BuildProgress(nodes, now)
	if p.Total != 3 || p.Approved != 1 || p.Submitted != 1 || p.Overdue != 1 {
		t.Fatalf("进度统计错误: %+v", p)
	}
}

func TestParseDue(t *testing.T) {
	now := testNow()
	cases := []struct {
		input string
		want  string
	}{
		{"2026-12-01", "2026-12-01 23:59:59"},
		{"2026/12/02", "2026-12-02 23:59:59"},
		{"12-03", "2026-12-03 23:59:59"},
		{"明天", "2026-11-27 23:59:59"},
		{"后天", "2026-11-28 23:59:59"},
		{"3天后", "2026-11-29 23:59:59"},
	}
	for _, c := range cases {
		got, err := ParseDue(c.input, now)
		if err != nil {
			t.Fatalf("%s 解析失败: %v", c.input, err)
		}
		if got.Format("2006-01-02 15:04:05") != c.want {
			t.Fatalf("%s 解析结果 %s，期望 %s", c.input, got.Format("2006-01-02 15:04:05"), c.want)
		}
	}
	if _, err := ParseDue("下个月", now); err == nil {
		t.Fatal("无法识别的日期应报错")
	}
	// 已过去的月日应落到明年。
	got, err := ParseDue("01-05", now)
	if err != nil || got.Year() != 2027 {
		t.Fatalf("跨年解析错误: %v %v", got, err)
	}
}

func TestIsWorkday(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	saturday := time.Date(2026, 11, 28, 10, 0, 0, 0, loc)
	if IsWorkday(saturday) {
		t.Fatal("周六不应为工作日")
	}
	friday := time.Date(2026, 11, 27, 10, 0, 0, 0, loc)
	if !IsWorkday(friday) {
		t.Fatal("周五应为工作日")
	}
}
