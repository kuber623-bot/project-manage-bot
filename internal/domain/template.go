package domain

type TemplateNode struct {
	Name            string
	DeliverableHint string
}

type Template struct {
	Key         string
	Name        string
	Description string
	Nodes       []TemplateNode
}

var templates = []Template{
	{
		Key:         "standard-dev",
		Name:        "标准研发流程",
		Description: "PRD → 需求评审 → 技术方案 → 技术评审 → 任务拆解 → 开发联调 → 测试验收 → 发布上线 → 业务验收",
		Nodes: []TemplateNode{
			{Name: "PRD", DeliverableHint: "PRD 文档链接"},
			{Name: "需求评审", DeliverableHint: "评审结论或会议纪要链接"},
			{Name: "技术评审", DeliverableHint: "评审结论或会议纪要链接"},
			{Name: "任务拆解", DeliverableHint: "任务清单与排期链接"},
			{Name: "开发联调", DeliverableHint: "代码分支或提测说明"},
			{Name: "测试验收", DeliverableHint: "测试报告链接"},
			{Name: "发布上线", DeliverableHint: "发布记录或上线确认链接"},
			{Name: "业务验收", DeliverableHint: "验收结论链接"},
		},
	},
	{
		Key:         "light",
		Name:        "轻量需求流程",
		Description: "需求确认 → 方案设计 → 开发实现 → 验收上线",
		Nodes: []TemplateNode{
			{Name: "需求确认", DeliverableHint: "需求说明链接"},
			{Name: "方案评审", DeliverableHint: "方案文档链接"},
			{Name: "开发实现", DeliverableHint: "代码分支或提测说明"},
			{Name: "验收上线", DeliverableHint: "验收结论或上线记录"},
		},
	},
}

// Templates 返回内置模板的副本。
func Templates() []Template {
	out := make([]Template, len(templates))
	copy(out, templates)
	return out
}

func FindTemplate(key string) (Template, bool) {
	for _, t := range templates {
		if t.Key == key {
			return t, true
		}
	}
	return Template{}, false
}
