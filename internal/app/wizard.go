package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/kuber623/project-manage-bot/internal/domain"
	"github.com/kuber623/project-manage-bot/internal/store"
	"github.com/kuber623/project-manage-bot/internal/wecom"
)

type createDraft struct {
	TemplateKey string       `json:"template_key"`
	Name        string       `json:"name"`
	StartIndex  int          `json:"start_index"`
	Nodes       []createNode `json:"nodes"`
}

type createNode struct {
	Name  string `json:"name"`
	Hint  string `json:"hint"`
	Owner string `json:"owner"`
	Due   string `json:"due"`
}

func parseDraft(w store.WizardSession) (createDraft, error) {
	var d createDraft
	err := json.Unmarshal([]byte(w.DraftJSON), &d)
	return d, err
}

func (s *Service) startCreate(ctx context.Context, chatID, userID, templateKey string) (Outbound, error) {
	tpl, ok := domain.FindTemplate(templateKey)
	if !ok {
		return reply("模板不存在，请发送「创建项目」重新选择。"), nil
	}
	draft := createDraft{TemplateKey: tpl.Key}
	for _, n := range tpl.Nodes {
		draft.Nodes = append(draft.Nodes, createNode{Name: n.Name, Hint: n.DeliverableHint})
	}
	if err := s.saveSession(ctx, chatID, userID, "create:name", draft); err != nil {
		return Outbound{}, err
	}
	return cards(chatID, inputCard("创建项目 · "+tpl.Name,
		"请发送项目名称，例如「618 活动改版」。发送「取消」可退出。")), nil
}

func (s *Service) continueSession(ctx context.Context, chatID, userID string, w store.WizardSession, text string) (Outbound, error) {
	switch {
	case w.Step == "create:name":
		return s.stepCreateName(ctx, chatID, userID, w, text)
	case w.Step == "create:start":
		return reply("请在上方卡片选择项目当前所在节点，或发送「取消」。"), nil
	case strings.HasPrefix(w.Step, "create:owner:"):
		return s.stepCreateOwner(ctx, chatID, userID, w, text)
	case strings.HasPrefix(w.Step, "create:due:"):
		return s.stepCreateDue(ctx, chatID, userID, w, text)
	case strings.HasPrefix(w.Step, "submit:"):
		return s.stepSubmit(ctx, chatID, userID, w, text)
	case strings.HasPrefix(w.Step, "reject:"):
		return s.stepReject(ctx, chatID, userID, w, text)
	case strings.HasPrefix(w.Step, "due:"):
		return s.stepChangeDue(ctx, chatID, userID, w, text)
	case strings.HasPrefix(w.Step, "extend_due:"):
		return s.stepExtendDue(ctx, chatID, userID, w, text)
	case strings.HasPrefix(w.Step, "extend_reason:"):
		return s.stepExtendReason(ctx, chatID, userID, w, text)
	case strings.HasPrefix(w.Step, "owner:"):
		return s.stepChangeOwner(ctx, chatID, userID, w, text)
	case w.Step == "create:confirm":
		return reply("请在上方卡片点击「确认创建」，或发送「取消」。"), nil
	default:
		return reply("当前操作已失效，发送「菜单」重新开始。"), nil
	}
}

func (s *Service) stepCreateName(ctx context.Context, chatID, userID string, w store.WizardSession, text string) (Outbound, error) {
	d, err := parseDraft(w)
	if err != nil {
		return reply("草稿已失效，请重新创建项目。"), nil
	}
	name := strings.TrimSpace(text)
	if name == "" || len([]rune(name)) > 40 {
		return reply("项目名称需为 1-40 个字符，请重新发送。"), nil
	}
	d.Name = name
	if err := s.saveSession(ctx, chatID, userID, "create:start", d); err != nil {
		return Outbound{}, err
	}
	return cards(chatID, startNodeCards(d)...), nil
}

func (s *Service) chooseStartNode(ctx context.Context, chatID, userID string, idx int) (Outbound, error) {
	w, ok, err := s.activeSession(ctx, chatID, userID)
	if err != nil {
		return Outbound{}, err
	}
	if !ok || w.Step != "create:start" {
		return reply("创建流程已结束或已过期，请发送「创建项目」重新开始。"), nil
	}
	d, err := parseDraft(w)
	if err != nil || idx < 0 || idx >= len(d.Nodes) {
		return reply("节点选择无效，请重新选择。"), nil
	}
	d.StartIndex = idx
	if err := s.saveSession(ctx, chatID, userID, fmt.Sprintf("create:owner:%d", idx), d); err != nil {
		return Outbound{}, err
	}
	return cards(chatID, inputCard("创建项目", ownerPrompt(d, idx))), nil
}

func (s *Service) stepCreateOwner(ctx context.Context, chatID, userID string, w store.WizardSession, text string) (Outbound, error) {
	idx, err := stepIndex(w.Step, "create:owner:")
	if err != nil {
		return reply("当前操作已失效，发送「取消」后重新创建。"), nil
	}
	members, err := s.resolveOwner(ctx, text, userID)
	if err != nil {
		return reply("查找成员失败：" + err.Error() + "\n请重新发送负责人姓名或成员账号。"), nil
	}
	switch len(members) {
	case 0:
		return reply(fmt.Sprintf("没有找到「%s」，请重新发送负责人姓名或成员账号。", strings.TrimSpace(text))), nil
	case 1:
		return s.applyCreateOwner(ctx, chatID, userID, w, idx, members[0].UserID)
	default:
		return cards(chatID, ownerPickCards(members)...), nil
	}
}

func (s *Service) applyCreateOwner(ctx context.Context, chatID, userID string, w store.WizardSession, idx int64, owner string) (Outbound, error) {
	d, err := parseDraft(w)
	if err != nil {
		return reply("草稿已失效，请重新创建项目。"), nil
	}
	if idx < 0 || int(idx) >= len(d.Nodes) {
		return reply("节点索引异常，请重新创建项目。"), nil
	}
	d.Nodes[int(idx)].Owner = owner
	if err := s.saveSession(ctx, chatID, userID, fmt.Sprintf("create:due:%d", idx), d); err != nil {
		return Outbound{}, err
	}
	return cards(chatID, inputCard("设置截止时间",
		fmt.Sprintf("节点「%s」负责人：%s\n请发送截止日期，如 2026-12-01、明天、3天后。", d.Nodes[int(idx)].Name, owner))), nil
}

func (s *Service) stepCreateDue(ctx context.Context, chatID, userID string, w store.WizardSession, text string) (Outbound, error) {
	idx, err := stepIndex(w.Step, "create:due:")
	if err != nil {
		return reply("当前操作已失效，请重新创建项目。"), nil
	}
	d, err := parseDraft(w)
	if err != nil || idx < 0 || int(idx) >= len(d.Nodes) {
		return reply("草稿已失效，请重新创建项目。"), nil
	}
	due, err := domain.ParseDue(text, s.now())
	if err != nil {
		return reply(err.Error()), nil
	}
	d.Nodes[int(idx)].Due = due.Format("2006-01-02")
	if int(idx)+1 < len(d.Nodes) {
		if err := s.saveSession(ctx, chatID, userID, fmt.Sprintf("create:owner:%d", idx+1), d); err != nil {
			return Outbound{}, err
		}
		return cards(chatID, inputCard("创建项目", ownerPrompt(d, int(idx)+1))), nil
	}
	if err := s.saveSession(ctx, chatID, userID, "create:confirm", d); err != nil {
		return Outbound{}, err
	}
	return cards(chatID, createConfirmCards(d)...), nil
}

func ownerPrompt(d createDraft, idx int) string {
	n := d.Nodes[idx]
	return fmt.Sprintf("项目「%s」\n第 %d/%d 个节点「%s」\n交付内容：%s\n\n请发送该节点负责人姓名，或输入「我」。",
		d.Name, idx+1, len(d.Nodes), n.Name, n.Hint)
}

func createConfirmCards(d createDraft) []wecom.Card {
	pages := chunk(d.Nodes, cardMaxRows)
	out := make([]wecom.Card, 0, len(pages))
	for i, page := range pages {
		c := wecom.NewCard(pageTitle("确认创建项目", i, len(pages)), d.Name)
		for j, n := range page {
			seq := i*cardMaxRows + j + 1
			value := fmt.Sprintf("%s · %s · 截止 %s", n.Name, n.Owner, n.Due)
			if seq <= d.StartIndex {
				value = fmt.Sprintf("%s · 已完成（存量接入）", n.Name)
			}
			c.AddRow(fmt.Sprintf("节点%d", seq), truncate(value, cardValueLimit))
		}
		if i == len(pages)-1 {
			c.AddButton("确认创建", "create:confirm", 1)
		}
		c.AddButton("取消", "create:cancel", 2)
		out = append(out, c)
	}
	return out
}

func (s *Service) finishCreate(ctx context.Context, chatID, userID string) (Outbound, error) {
	w, ok, err := s.activeSession(ctx, chatID, userID)
	if err != nil {
		return Outbound{}, err
	}
	if !ok || w.Step != "create:confirm" {
		return reply("创建流程已结束或已过期，请发送「创建项目」重新开始。"), nil
	}
	d, err := parseDraft(w)
	if err != nil || d.Name == "" || len(d.Nodes) == 0 {
		return reply("草稿已失效，请重新创建项目。"), nil
	}

	now := s.now()
	p := domain.Project{
		Name:        d.Name,
		TemplateKey: d.TemplateKey,
		ChatID:      chatID,
		OwnerUserID: userID,
		Status:      domain.ProjectActive,
		CreatedAt:   now,
	}
	nodes := make([]domain.Node, 0, len(d.Nodes))
	for i, n := range d.Nodes {
		if i < d.StartIndex {
			reviewedAt := now
			nodes = append(nodes, domain.Node{
				Name:            n.Name,
				DeliverableHint: n.Hint,
				OwnerUserID:     "-",
				DueAt:           now,
				Status:          domain.NodeApproved,
				SubmissionText:  "接入存量项目，节点创建时默认已完成",
				ReviewedBy:      userID,
				ReviewedAt:      &reviewedAt,
				UpdatedAt:       now,
			})
			continue
		}
		due, err := domain.ParseDue(n.Due, now)
		if err != nil {
			return reply(fmt.Sprintf("节点「%s」的截止时间无效，请重新创建项目。", n.Name)), nil
		}
		nodes = append(nodes, domain.Node{
			Name:            n.Name,
			DeliverableHint: n.Hint,
			OwnerUserID:     n.Owner,
			DueAt:           due,
			Status:          domain.NodePending,
			UpdatedAt:       now,
		})
	}
	if err := s.store.CreateProject(ctx, &p, nodes); err != nil {
		return Outbound{}, err
	}
	_ = s.store.DeleteWizard(ctx, chatID, userID)
	s.audit(ctx, userID, "project.create", fmt.Sprintf("project:%d", p.ID),
		fmt.Sprintf("%s；接入起点：第 %d 个节点", p.Name, d.StartIndex+1))

	created, err := s.store.ListNodes(ctx, p.ID)
	if err != nil {
		return reply(fmt.Sprintf("项目「%s」已创建。", p.Name)), nil
	}
	msg := fmt.Sprintf("项目「%s」已创建，共 %d 个节点。", p.Name, len(created))
	if d.StartIndex > 0 {
		msg = fmt.Sprintf("项目「%s」已接入，前 %d 个节点按已完成处理，共 %d 个节点。",
			p.Name, d.StartIndex, len(created))
	}
	return Outbound{
		ReplyText: msg,
		ChatID:    chatID,
		Cards:     projectDetailCards(p, created, userID),
	}, nil
}

func (s *Service) pickOwner(ctx context.Context, chatID, userID, ownerID string) (Outbound, error) {
	w, ok, err := s.activeSession(ctx, chatID, userID)
	if err != nil {
		return Outbound{}, err
	}
	if !ok {
		return reply("操作已过期，请重新开始。"), nil
	}
	switch {
	case strings.HasPrefix(w.Step, "create:owner:"):
		idx, err := stepIndex(w.Step, "create:owner:")
		if err != nil {
			return reply("当前操作已失效，请重新开始。"), nil
		}
		return s.applyCreateOwner(ctx, chatID, userID, w, idx, ownerID)
	case strings.HasPrefix(w.Step, "owner:"):
		id, err := stepIndex(w.Step, "owner:")
		if err != nil {
			return reply("当前操作已失效，请重新开始。"), nil
		}
		if err := s.store.DeleteWizard(ctx, chatID, userID); err != nil {
			return Outbound{}, err
		}
		return s.updateNodeOwner(ctx, chatID, userID, id, ownerID)
	}
	return reply("无法识别的操作。"), nil
}

func (s *Service) stepSubmit(ctx context.Context, chatID, userID string, w store.WizardSession, text string) (Outbound, error) {
	id, err := stepIndex(w.Step, "submit:")
	if err != nil {
		return reply("当前操作已失效，请重新提交。"), nil
	}
	p, n, err := s.nodeContext(ctx, id)
	if err != nil {
		return reply("节点不存在或已被删除。"), nil
	}
	if !canSubmit(p, n, userID) {
		return reply("你没有该节点的提交权限。"), nil
	}
	if err := n.Submit(text, s.now()); err != nil {
		return reply("提交失败：" + err.Error()), nil
	}
	if err := s.store.UpdateNode(ctx, n); err != nil {
		return Outbound{}, err
	}
	_ = s.store.DeleteWizard(ctx, chatID, userID)
	s.audit(ctx, userID, "node.submit", fmt.Sprintf("node:%d", n.ID), n.SubmissionText)
	_ = s.enqueueNow(ctx, store.JobReviewRequest, p.ID, n.ID)
	return reply(fmt.Sprintf("已提交「%s」的交付物，等待 %s 验收。", n.Name, p.OwnerUserID)), nil
}

func (s *Service) stepReject(ctx context.Context, chatID, userID string, w store.WizardSession, text string) (Outbound, error) {
	id, err := stepIndex(w.Step, "reject:")
	if err != nil {
		return reply("当前操作已失效，请重新验收。"), nil
	}
	p, n, err := s.nodeContext(ctx, id)
	if err != nil {
		return reply("节点不存在或已被删除。"), nil
	}
	if p.OwnerUserID != userID {
		return reply("只有项目负责人可以驳回。"), nil
	}
	if err := n.Reject(userID, text, s.now()); err != nil {
		return reply("驳回失败：" + err.Error()), nil
	}
	if err := s.store.UpdateNode(ctx, n); err != nil {
		return Outbound{}, err
	}
	_ = s.store.DeleteWizard(ctx, chatID, userID)
	s.audit(ctx, userID, "node.reject", fmt.Sprintf("node:%d", n.ID), n.RejectReason)
	_ = s.enqueueNow(ctx, store.JobReviewResult, p.ID, n.ID)
	return reply(fmt.Sprintf("已驳回「%s」，原因：%s。已通知负责人重新提交。", n.Name, n.RejectReason)), nil
}

func (s *Service) stepChangeDue(ctx context.Context, chatID, userID string, w store.WizardSession, text string) (Outbound, error) {
	id, err := stepIndex(w.Step, "due:")
	if err != nil {
		return reply("当前操作已失效，请重新操作。"), nil
	}
	p, n, err := s.nodeContext(ctx, id)
	if err != nil {
		return reply("节点不存在或已被删除。"), nil
	}
	if p.OwnerUserID != userID {
		return reply("只有项目负责人可以修改截止时间。"), nil
	}
	due, err := domain.ParseDue(text, s.now())
	if err != nil {
		return reply(err.Error()), nil
	}
	n.DueAt = due
	n.UpdatedAt = s.now()
	if err := s.store.UpdateNode(ctx, n); err != nil {
		return Outbound{}, err
	}
	_ = s.store.DeleteWizard(ctx, chatID, userID)
	s.audit(ctx, userID, "node.due", fmt.Sprintf("node:%d", n.ID), due.Format("2006-01-02"))
	_ = s.enqueueNow(ctx, store.JobDueChanged, p.ID, n.ID)
	return reply(fmt.Sprintf("已将「%s」截止时间改为 %s，并通知负责人。", n.Name, due.Format("2006-01-02"))), nil
}

func (s *Service) stepChangeOwner(ctx context.Context, chatID, userID string, w store.WizardSession, text string) (Outbound, error) {
	id, err := stepIndex(w.Step, "owner:")
	if err != nil {
		return reply("当前操作已失效，请重新操作。"), nil
	}
	members, err := s.resolveOwner(ctx, text, userID)
	if err != nil {
		return reply("查找成员失败：" + err.Error()), nil
	}
	switch len(members) {
	case 0:
		return reply(fmt.Sprintf("没有找到「%s」，请重新发送负责人姓名或成员账号。", strings.TrimSpace(text))), nil
	case 1:
		if err := s.store.DeleteWizard(ctx, chatID, userID); err != nil {
			return Outbound{}, err
		}
		return s.updateNodeOwner(ctx, chatID, userID, id, members[0].UserID)
	default:
		return cards(chatID, ownerPickCards(members)...), nil
	}
}

func (s *Service) updateNodeOwner(ctx context.Context, chatID, userID string, nodeID int64, owner string) (Outbound, error) {
	p, n, err := s.nodeContext(ctx, nodeID)
	if err != nil {
		return reply("节点不存在或已被删除。"), nil
	}
	if p.OwnerUserID != userID {
		return reply("只有项目负责人可以修改负责人。"), nil
	}
	n.OwnerUserID = owner
	n.UpdatedAt = s.now()
	if err := s.store.UpdateNode(ctx, n); err != nil {
		return Outbound{}, err
	}
	s.audit(ctx, userID, "node.owner", fmt.Sprintf("node:%d", n.ID), owner)
	_ = s.enqueueNow(ctx, store.JobOwnerChanged, p.ID, n.ID)
	return reply(fmt.Sprintf("已将「%s」负责人改为 %s，并通知对方。", n.Name, owner)), nil
}

func stepIndex(step, prefix string) (int64, error) {
	return strconv.ParseInt(strings.TrimPrefix(step, prefix), 10, 64)
}

type extendDraft struct {
	Due string `json:"due"`
}

func (s *Service) stepExtendDue(ctx context.Context, chatID, userID string, w store.WizardSession, text string) (Outbound, error) {
	id, err := stepIndex(w.Step, "extend_due:")
	if err != nil {
		return reply("当前操作已失效，请重新申请延期。"), nil
	}
	p, n, err := s.nodeContext(ctx, id)
	if err != nil {
		return reply("节点不存在或已被删除。"), nil
	}
	if !canSubmit(p, n, userID) || n.Status == domain.NodeApproved {
		return reply("只有节点负责人可以申请延期。"), nil
	}
	due, err := domain.ParseDue(text, s.now())
	if err != nil {
		return reply(err.Error()), nil
	}
	if !due.After(n.DueAt) {
		return reply(fmt.Sprintf("新截止日期需晚于当前截止时间 %s。", n.DueAt.Format("2006-01-02"))), nil
	}
	if err := s.saveSession(ctx, chatID, userID, fmt.Sprintf("extend_reason:%d", n.ID), extendDraft{Due: due.Format("2006-01-02")}); err != nil {
		return Outbound{}, err
	}
	return cards(chatID, inputCard("申请延期",
		fmt.Sprintf("将「%s」推迟到 %s。\n请补充延期原因，会记录在节点留痕中。", n.Name, due.Format("2006-01-02")))), nil
}

func (s *Service) stepExtendReason(ctx context.Context, chatID, userID string, w store.WizardSession, text string) (Outbound, error) {
	id, err := stepIndex(w.Step, "extend_reason:")
	if err != nil {
		return reply("当前操作已失效，请重新申请延期。"), nil
	}
	p, n, err := s.nodeContext(ctx, id)
	if err != nil {
		return reply("节点不存在或已被删除。"), nil
	}
	if !canSubmit(p, n, userID) || n.Status == domain.NodeApproved {
		return reply("只有节点负责人可以申请延期。"), nil
	}
	reason := strings.TrimSpace(text)
	if reason == "" || len([]rune(reason)) > 200 {
		return reply("延期原因需为 1-200 个字符，请重新发送。"), nil
	}
	var d extendDraft
	if err := json.Unmarshal([]byte(w.DraftJSON), &d); err != nil || d.Due == "" {
		return reply("延期草稿已失效，请重新申请。"), nil
	}
	due, err := domain.ParseDue(d.Due, s.now())
	if err != nil || !due.After(n.DueAt) {
		return reply("延期日期已失效，请重新申请。"), nil
	}

	now := s.now()
	ext := domain.Extension{
		NodeID:      n.ID,
		OldDueAt:    n.DueAt,
		NewDueAt:    due,
		Reason:      reason,
		RequestedBy: userID,
		CreatedAt:   now,
	}
	n.DueAt = due
	n.UpdatedAt = now
	if err := s.store.ApplyExtension(ctx, n, ext); err != nil {
		return Outbound{}, err
	}
	_ = s.store.DeleteWizard(ctx, chatID, userID)
	s.audit(ctx, userID, "node.extend", fmt.Sprintf("node:%d", n.ID), reason)
	_ = s.enqueueNow(ctx, store.JobExtension, p.ID, n.ID)
	return reply(fmt.Sprintf("已将「%s」推迟到 %s，延期原因已记录。", n.Name, due.Format("2006-01-02"))), nil
}
