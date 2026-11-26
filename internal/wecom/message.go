package wecom

import (
	"encoding/xml"
	"regexp"
	"strings"
)

// Inbound 回调消息；群会话 id 兼容 ChatId / Chatid 两种命名。
type Inbound struct {
	ToUserName   string
	FromUserName string
	CreateTime   int64
	MsgType      string
	Content      string
	MsgID        string
	Event        string
	EventKey     string
	ChatID       string
	AgentID      string
	TaskID       string
}

type inboundXML struct {
	XMLName      xml.Name `xml:"xml"`
	ToUserName   string   `xml:"ToUserName"`
	FromUserName string   `xml:"FromUserName"`
	CreateTime   int64    `xml:"CreateTime"`
	MsgType      string   `xml:"MsgType"`
	Content      string   `xml:"Content"`
	MsgID        string   `xml:"MsgId"`
	Event        string   `xml:"Event"`
	EventKey     string   `xml:"EventKey"`
	ChatID       string   `xml:"ChatId"`
	ChatIDLower  string   `xml:"Chatid"`
	AgentID      string   `xml:"AgentID"`
	TaskID       string   `xml:"TaskId"`
	CardEvent    struct {
		EventKey string `xml:"EventKey"`
	} `xml:"CardEvent"`
}

func ParseInbound(data []byte) (*Inbound, error) {
	var raw inboundXML
	if err := xml.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	chatID := raw.ChatID
	if chatID == "" {
		chatID = raw.ChatIDLower
	}
	eventKey := raw.EventKey
	if eventKey == "" {
		eventKey = raw.CardEvent.EventKey
	}
	return &Inbound{
		ToUserName:   raw.ToUserName,
		FromUserName: raw.FromUserName,
		CreateTime:   raw.CreateTime,
		MsgType:      raw.MsgType,
		Content:      raw.Content,
		MsgID:        raw.MsgID,
		Event:        raw.Event,
		EventKey:     eventKey,
		ChatID:       chatID,
		AgentID:      raw.AgentID,
		TaskID:       raw.TaskID,
	}, nil
}

var leadingMention = regexp.MustCompile(`^\s*(?:@\S+\s+)+`)

func CleanText(text string) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\u200b", ""))
	return strings.TrimSpace(leadingMention.ReplaceAllString(text, ""))
}
