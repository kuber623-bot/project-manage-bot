package domain

import "testing"

func TestStandardTemplate(t *testing.T) {
	tpl, ok := FindTemplate("standard-dev")
	if !ok {
		t.Fatal("标准研发流程模板不存在")
	}
	want := []string{"PRD", "需求评审", "技术方案", "技术评审", "任务拆解", "开发联调", "测试验收", "发布上线", "业务验收"}
	if len(tpl.Nodes) != len(want) {
		t.Fatalf("节点数应为 %d，实际 %d", len(want), len(tpl.Nodes))
	}
	for i, name := range want {
		if tpl.Nodes[i].Name != name {
			t.Fatalf("第 %d 个节点应为 %s，实际 %s", i+1, name, tpl.Nodes[i].Name)
		}
		if tpl.Nodes[i].DeliverableHint == "" {
			t.Fatalf("节点 %s 缺少交付内容说明", name)
		}
	}
}

func TestTemplatesValid(t *testing.T) {
	seen := make(map[string]bool)
	for _, tpl := range Templates() {
		if tpl.Key == "" || tpl.Name == "" || len(tpl.Nodes) == 0 {
			t.Fatalf("模板信息不完整: %+v", tpl)
		}
		if seen[tpl.Key] {
			t.Fatalf("模板 key 重复: %s", tpl.Key)
		}
		seen[tpl.Key] = true
		for _, n := range tpl.Nodes {
			if n.Name == "" || n.DeliverableHint == "" {
				t.Fatalf("模板 %s 存在不完整节点: %+v", tpl.Key, n)
			}
		}
	}
}
