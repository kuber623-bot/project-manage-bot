package wecom

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func testKey(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString(raw)
	return encoded[:len(encoded)-1] // 去掉末尾 '='，符合企微 43 位 key
}

func TestEncryptDecryptRoundTrip(t *testing.T) {
	key := testKey(t)
	msg := []byte(`<xml><Content><![CDATA[你好，项目进度]]></Content></xml>`)
	encrypted, err := Encrypt(key, msg, "ww123456")
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	plain, corpID, err := Decrypt(key, encrypted)
	if err != nil {
		t.Fatalf("解密失败: %v", err)
	}
	if !bytes.Equal(plain, msg) {
		t.Fatalf("解密结果不一致: %s", plain)
	}
	if corpID != "ww123456" {
		t.Fatalf("CorpID 不一致: %s", corpID)
	}
}

func TestDecryptInvalidKey(t *testing.T) {
	key := testKey(t)
	encrypted, err := Encrypt(key, []byte("hello"), "corp")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Decrypt(testKey(t), encrypted); err == nil {
		t.Fatal("错误 key 解密应失败")
	}
}

func TestSignature(t *testing.T) {
	sig := Signature("token", "123", "nonce", "encrypted")
	if !VerifySignature("token", "123", "nonce", "encrypted", sig) {
		t.Fatal("签名校验应通过")
	}
	if VerifySignature("token", "124", "nonce", "encrypted", sig) {
		t.Fatal("篡改 timestamp 后签名应失败")
	}
}

func TestParseInboundAndCleanText(t *testing.T) {
	body := []byte(`<xml>
		<ToUserName><![CDATA[corp]]></ToUserName>
		<FromUserName><![CDATA[zhangsan]]></FromUserName>
		<CreateTime>1730000000</CreateTime>
		<MsgType><![CDATA[text]]></MsgType>
		<Content><![CDATA[@项目机器人 创建项目]]></Content>
		<MsgId>1001</MsgId>
		<ChatId><![CDATA[chat-1]]></ChatId>
	</xml>`)
	msg, err := ParseInbound(body)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if msg.FromUserName != "zhangsan" || msg.ChatID != "chat-1" || msg.MsgID != "1001" {
		t.Fatalf("字段解析错误: %+v", msg)
	}
	if got := CleanText(msg.Content); got != "创建项目" {
		t.Fatalf("清理 @ 后得到 %q", got)
	}

	cardBody := []byte(`<xml>
		<ToUserName><![CDATA[corp]]></ToUserName>
		<FromUserName><![CDATA[lisi]]></FromUserName>
		<MsgType><![CDATA[event]]></MsgType>
		<Event><![CDATA[template_card_event]]></Event>
		<ChatId><![CDATA[chat-1]]></ChatId>
		<CardEvent><EventKey><![CDATA[menu:create]]></EventKey></CardEvent>
	</xml>`)
	card, err := ParseInbound(cardBody)
	if err != nil {
		t.Fatalf("卡片事件解析失败: %v", err)
	}
	if card.EventKey != "menu:create" || card.Event != "template_card_event" {
		t.Fatalf("卡片事件字段错误: %+v", card)
	}
}
