package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kuber623/project-manage-bot/internal/domain"
	"github.com/kuber623/project-manage-bot/internal/wecom"
)

func TestCardsRespectWecomLimits(t *testing.T) {
	tpl, ok := domain.FindTemplate("standard-dev")
	if !ok {
		t.Fatal("标准研发流程模板不存在")
	}
	p := domain.Project{ID: 1, Name: "示例项目名称较长用于测试截断", ChatID: "chat", OwnerUserID: "po"}
	nodes := make([]domain.Node, 0, len(tpl.Nodes))
	for i, tn := range tpl.Nodes {
		nodes = append(nodes, domain.Node{
			ID: int64(i + 1), ProjectID: p.ID, Seq: i + 1,
			Name: tn.Name, DeliverableHint: tn.DeliverableHint,
			OwnerUserID: "zhangsan", DueAt: time.Now().AddDate(0, 0, i+1),
			Status: domain.NodePending, UpdatedAt: time.Now(),
		})
	}
	if len(nodes) < 7 {
		t.Fatalf("需要多页场景，当前节点数 %d", len(nodes))
	}

	detail := projectDetailCards(p, nodes, "po")
	assertCards(t, detail)
	reachable := make(map[string]bool)
	for _, c := range detail {
		for _, b := range c.ButtonList {
			reachable[b.Key] = true
		}
	}
	if len(reachable) != len(nodes) {
		t.Fatalf("分页后应能到达全部 %d 个节点，实际 %d", len(nodes), len(reachable))
	}

	names := map[int64]string{}
	for _, n := range nodes {
		names[n.ProjectID] = p.Name
	}
	assertCards(t, myNodesCards(nodes, names))

	projects := make([]domain.Project, 0, 8)
	progresses := map[int64]domain.Progress{}
	for i := 0; i < 8; i++ {
		proj := domain.Project{ID: int64(i + 1), Name: fmt.Sprintf("项目%d", i+1)}
		projects = append(projects, proj)
		progresses[proj.ID] = domain.Progress{Total: 3, Approved: 1}
	}
	assertCards(t, projectsCards(projects, progresses))
	assertCards(t, templatesCards())

	draft := createDraft{Name: p.Name, TemplateKey: tpl.Key}
	for _, tn := range tpl.Nodes {
		draft.Nodes = append(draft.Nodes, createNode{Name: tn.Name, Hint: tn.DeliverableHint, Owner: "zhangsan", Due: "2026-12-01"})
	}
	assertCards(t, createConfirmCards(draft))
	assertCards(t, startNodeCards(draft))

	worst := nodes[0]
	worst.Status = domain.NodeSubmitted
	worst.SubmissionText = strings.Repeat("提交说明", 10)
	worst.RejectReason = "缺少测试报告与验收标准，请补充后重新提交"
	extensions := []domain.Extension{
		{NodeID: worst.ID, OldDueAt: time.Now(), NewDueAt: time.Now().AddDate(0, 0, 3), Reason: "等待接口联调"},
		{NodeID: worst.ID, OldDueAt: time.Now(), NewDueAt: time.Now().AddDate(0, 0, 5), Reason: "等待测试环境"},
	}
	assertCards(t, []wecom.Card{nodeCard(p, worst, "po", extensions)})
}

func assertCards(t *testing.T, cards []wecom.Card) {
	t.Helper()
	if len(cards) == 0 {
		t.Fatal("未生成卡片")
	}
	for _, c := range cards {
		if len(c.HorizontalList) > cardMaxRows {
			t.Fatalf("卡片「%s」行数 %d 超过限制 %d", c.MainTitle.Title, len(c.HorizontalList), cardMaxRows)
		}
		if len(c.ButtonList) > cardMaxButtons {
			t.Fatalf("卡片「%s」按钮数 %d 超过限制 %d", c.MainTitle.Title, len(c.ButtonList), cardMaxButtons)
		}
		for _, row := range c.HorizontalList {
			if n := len([]rune(row.KeyName)); n > 5 {
				t.Fatalf("卡片「%s」键名「%s」长度 %d 超过 5", c.MainTitle.Title, row.KeyName, n)
			}
			if n := len([]rune(row.Value)); n > cardValueLimit {
				t.Fatalf("卡片「%s」值「%s」长度 %d 超过 %d", c.MainTitle.Title, row.Value, n, cardValueLimit)
			}
		}
		for _, b := range c.ButtonList {
			if n := len([]rune(b.Text)); n > 10 {
				t.Fatalf("卡片「%s」按钮文案「%s」长度 %d 超过 10", c.MainTitle.Title, b.Text, n)
			}
		}
	}
}
