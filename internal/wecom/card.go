package wecom

// Card 按钮交互型模板卡片。
type Card struct {
	CardType       string           `json:"card_type"`
	Source         CardSource       `json:"source"`
	MainTitle      CardTitle        `json:"main_title"`
	SubTitleText   string           `json:"sub_title_text,omitempty"`
	HorizontalList []CardHorizontal `json:"horizontal_content_list,omitempty"`
	ButtonList     []CardButton     `json:"button_list,omitempty"`
	CardAction     CardAction       `json:"card_action"`
}

type CardSource struct {
	Desc      string `json:"desc,omitempty"`
	DescColor int    `json:"desc_color,omitempty"`
}

type CardTitle struct {
	Title string `json:"title"`
	Desc  string `json:"desc,omitempty"`
}

type CardHorizontal struct {
	KeyName string `json:"keyname"`
	Value   string `json:"value"`
}

type CardButton struct {
	Text  string `json:"text"`
	Key   string `json:"key"`
	Style int    `json:"style"`
}

// CardAction type=1 表示不跳转。
type CardAction struct {
	Type int    `json:"type"`
	URL  string `json:"url,omitempty"`
}

func NewCard(title, desc string) Card {
	return Card{
		CardType:   "button_interaction",
		Source:     CardSource{Desc: "项目进度机器人", DescColor: 1},
		MainTitle:  CardTitle{Title: title, Desc: desc},
		CardAction: CardAction{Type: 1},
	}
}

// AddButton style 1 为主按钮、2 为次按钮。
func (c *Card) AddButton(text, key string, style int) {
	c.ButtonList = append(c.ButtonList, CardButton{Text: text, Key: key, Style: style})
}

func (c *Card) AddRow(name, value string) {
	c.HorizontalList = append(c.HorizontalList, CardHorizontal{KeyName: name, Value: value})
}
