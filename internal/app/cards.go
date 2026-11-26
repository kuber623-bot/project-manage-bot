package app

import (
	"fmt"
	"strings"

	"github.com/kuber623/project-manage-bot/internal/domain"
	"github.com/kuber623/project-manage-bot/internal/wecom"
)

func menuCard() wecom.Card {
	c := wecom.NewCard("项目进度机器人", "选择操作，也可以直接输入：创建项目 / 进度 / 我的节点")
	c.AddButton("创建项目", "menu:create", 1)
	c.AddButton("查看进度", "menu:progress", 2)
	c.AddButton("我的节点", "menu:mine", 2)
	return c
}

const (
	cardMaxRows    = 6
	cardMaxButtons = 6
	cardValueLimit = 30
)

func templatesCards() []wecom.Card {
	pages := chunk(domain.Templates(), cardMaxRows)
	out := make([]wecom.Card, 0, len(pages))
	for i, page := range pages {
		c := wecom.NewCard(pageTitle("选择流程模板", i, len(pages)), "模板节点固定，创建后逐节点填写负责人和截止时间")
		for _, t := range page {
			c.AddRow(keyName(t.Name), fmt.Sprintf("%d 个节点", len(t.Nodes)))
			c.AddButton("选择"+t.Name, "tpl:"+t.Key, 1)
		}
		out = append(out, c)
	}
	return out
}

func startNodeCards(d createDraft) []wecom.Card {
	pages := chunk(d.Nodes, cardMaxRows)
	out := make([]wecom.Card, 0, len(pages))
	for i, page := range pages {
		c := wecom.NewCard(pageTitle("项目当前进行到哪个节点", i, len(pages)),
			"选择后，之前的节点自动标记为已完成；新项目请选择第 1 个节点。")
		for j, n := range page {
			c.AddButton(truncate(n.Name, 8), fmt.Sprintf("create:start:%d", i*cardMaxRows+j), 1)
		}
		out = append(out, c)
	}
	return out
}

func inputCard(title, desc string) wecom.Card {
	return wecom.NewCard(title, desc)
}

func projectsCards(projects []domain.Project, progresses map[int64]domain.Progress) []wecom.Card {
	if len(projects) == 0 {
		c := wecom.NewCard("项目进度", "还没有项目，先创建一个。")
		c.AddButton("创建项目", "menu:create", 1)
		return []wecom.Card{c}
	}
	pages := chunk(projects, cardMaxRows)
	out := make([]wecom.Card, 0, len(pages))
	for i, page := range pages {
		c := wecom.NewCard(pageTitle("项目进度", i, len(pages)), "点击项目查看节点详情")
		for _, p := range page {
			prog := progresses[p.ID]
			c.AddRow(keyName(p.Name), truncate(prog.String(), cardValueLimit))
			c.AddButton("查看 "+truncate(p.Name, 6), fmt.Sprintf("project:%d", p.ID), 2)
		}
		out = append(out, c)
	}
	return out
}

func projectDetailCards(p domain.Project, nodes []domain.Node, viewer string) []wecom.Card {
	prog := domain.BuildProgress(nodes, timeNow())
	if len(nodes) == 0 {
		c := wecom.NewCard(p.Name, prog.String())
		c.AddButton("刷新进度", fmt.Sprintf("project:%d", p.ID), 2)
		return []wecom.Card{c}
	}
	pages := chunk(nodes, cardMaxRows)
	out := make([]wecom.Card, 0, len(pages))
	for i, page := range pages {
		c := wecom.NewCard(pageTitle(p.Name, i, len(pages)), prog.String())
		for _, n := range page {
			c.AddRow(keyName(n.Name), truncate(nodeSummary(n), cardValueLimit))
		}
		for _, n := range page {
			if n.Status == domain.NodeApproved {
				continue
			}
			c.AddButton(nodeButtonText(n), fmt.Sprintf("node:%d", n.ID), 2)
		}
		if len(c.ButtonList) == 0 {
			c.AddButton("刷新进度", fmt.Sprintf("project:%d", p.ID), 2)
		}
		out = append(out, c)
	}
	return out
}

func myNodesCards(nodes []domain.Node, projectNames map[int64]string) []wecom.Card {
	if len(nodes) == 0 {
		return []wecom.Card{wecom.NewCard("我的节点", "暂无待处理节点。")}
	}
	pages := chunk(nodes, cardMaxRows)
	out := make([]wecom.Card, 0, len(pages))
	for i, page := range pages {
		c := wecom.NewCard(pageTitle("我的节点", i, len(pages)), "按截止时间排序，点击节点可提交交付物")
		for _, n := range page {
			summary := fmt.Sprintf("%s · %s", projectNames[n.ProjectID], nodeSummary(n))
			c.AddRow(keyName(n.Name), truncate(summary, cardValueLimit))
			c.AddButton(truncate(n.Name, 8), fmt.Sprintf("node:%d", n.ID), 2)
		}
		out = append(out, c)
	}
	return out
}

func ownerPickCards(members []wecom.Member) []wecom.Card {
	if len(members) == 0 {
		return []wecom.Card{wecom.NewCard("选择负责人", "没有匹配到成员，请重新输入姓名或账号。")}
	}
	pages := chunk(members, cardMaxRows)
	out := make([]wecom.Card, 0, len(pages))
	for i, page := range pages {
		c := wecom.NewCard(pageTitle("选择负责人", i, len(pages)), "匹配到多个成员，请点击选择")
		for _, m := range page {
			c.AddRow(keyName(m.Name), truncate(m.UserID, cardValueLimit))
			c.AddButton(truncate(m.Name, 8), "pickowner:"+m.UserID, 2)
		}
		out = append(out, c)
	}
	return out
}

func nodeCard(p domain.Project, n domain.Node, viewer string, extensions []domain.Extension) wecom.Card {
	c := wecom.NewCard(n.Name, fmt.Sprintf("%s · 第 %d 个节点", p.Name, n.Seq))
	c.AddRow("负责人", truncate(n.OwnerUserID, 20))
	c.AddRow("截止时间", n.DueAt.Format("2006-01-02 15:04"))
	c.AddRow("状态", domain.StatusLabel(n.Status))
	c.AddRow("交付内容", truncate(n.DeliverableHint, cardValueLimit))
	if n.RejectReason != "" {
		c.AddRow("验收意见", "已驳回："+truncate(n.RejectReason, 20))
	} else if n.SubmissionText != "" {
		c.AddRow("已提交", truncate(n.SubmissionText, cardValueLimit))
	}
	if len(extensions) > 0 {
		last := extensions[len(extensions)-1]
		c.AddRow("延期记录", fmt.Sprintf("%d 次 · %s", len(extensions), truncate(last.Reason, 20)))
	}

	isOwner := n.OwnerUserID == viewer
	isProjectOwner := p.OwnerUserID == viewer
	switch n.Status {
	case domain.NodePending:
		if isOwner || isProjectOwner {
			c.AddButton("提交交付物", fmt.Sprintf("node:submit:%d", n.ID), 1)
		}
	case domain.NodeSubmitted:
		if isProjectOwner {
			c.AddButton("验收通过", fmt.Sprintf("node:approve:%d", n.ID), 1)
			c.AddButton("驳回", fmt.Sprintf("node:reject:%d", n.ID), 2)
		}
	}
	if (isOwner || isProjectOwner) && n.Status != domain.NodeApproved {
		c.AddButton("申请延期", fmt.Sprintf("node:extend:%d", n.ID), 2)
	}
	if isProjectOwner {
		c.AddButton("改截止时间", fmt.Sprintf("node:due:%d", n.ID), 2)
		c.AddButton("改负责人", fmt.Sprintf("node:owner:%d", n.ID), 2)
	}
	return c
}

func nodeSummary(n domain.Node) string {
	status := domain.StatusLabel(n.Status)
	if n.IsOverdue(timeNow()) {
		status += "（逾期）"
	}
	return fmt.Sprintf("%s · %s · %s", n.OwnerUserID, n.DueAt.Format("01-02"), status)
}

func nodeButtonText(n domain.Node) string {
	return fmt.Sprintf("%d.%s", n.Seq, truncate(n.Name, 6))
}

func truncate(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-1]) + "…"
}

// keyName 控制键名长度，企微卡片键名最多展示 5 个字。
func keyName(s string) string {
	return truncate(s, 5)
}

func pageTitle(base string, index, total int) string {
	if total <= 1 {
		return base
	}
	return fmt.Sprintf("%s（%d/%d）", base, index+1, total)
}

func chunk[T any](items []T, size int) [][]T {
	if len(items) == 0 {
		return nil
	}
	pages := make([][]T, 0, (len(items)+size-1)/size)
	for len(items) > size {
		pages = append(pages, items[:size])
		items = items[size:]
	}
	return append(pages, items)
}
