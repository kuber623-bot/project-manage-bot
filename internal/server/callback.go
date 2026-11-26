package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kuber623/project-manage-bot/internal/app"
	"github.com/kuber623/project-manage-bot/internal/wecom"
)

type CallbackConfig struct {
	CorpID string
	Token  string
	AESKey string
}

type Callback struct {
	cfg    CallbackConfig
	svc    *app.Service
	sender wecom.Sender
	log    *slog.Logger
}

func NewCallback(cfg CallbackConfig, svc *app.Service, sender wecom.Sender, log *slog.Logger) *Callback {
	return &Callback{cfg: cfg, svc: svc, sender: sender, log: log}
}

func (h *Callback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.verify(w, r)
	case http.MethodPost:
		h.receive(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *Callback) verify(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	sig := signatureParam(q.Get("msg_signature"), q.Get("signature"))
	ts, nonce, echo := q.Get("timestamp"), q.Get("nonce"), q.Get("echostr")
	if !wecom.VerifySignature(h.cfg.Token, ts, nonce, echo, sig) {
		http.Error(w, "invalid signature", http.StatusForbidden)
		return
	}
	msg, corpID, err := wecom.Decrypt(h.cfg.AESKey, echo)
	if err != nil {
		http.Error(w, "decrypt failed", http.StatusForbidden)
		return
	}
	if h.cfg.CorpID != "" && corpID != h.cfg.CorpID {
		http.Error(w, "corp id mismatch", http.StatusForbidden)
		return
	}
	_, _ = w.Write(msg)
}

func (h *Callback) receive(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		http.Error(w, "read body failed", http.StatusBadRequest)
		return
	}
	var envelope struct {
		Encrypt string `xml:"Encrypt"`
	}
	if err := xml.Unmarshal(body, &envelope); err != nil || envelope.Encrypt == "" {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	q := r.URL.Query()
	sig := signatureParam(q.Get("msg_signature"), q.Get("signature"))
	ts, nonce := q.Get("timestamp"), q.Get("nonce")
	if !wecom.VerifySignature(h.cfg.Token, ts, nonce, envelope.Encrypt, sig) {
		http.Error(w, "invalid signature", http.StatusForbidden)
		return
	}
	plain, corpID, err := wecom.Decrypt(h.cfg.AESKey, envelope.Encrypt)
	if err != nil {
		h.log.Warn("回调解密失败", "err", err)
		http.Error(w, "decrypt failed", http.StatusForbidden)
		return
	}
	if h.cfg.CorpID != "" && corpID != h.cfg.CorpID {
		http.Error(w, "corp id mismatch", http.StatusForbidden)
		return
	}
	msg, err := wecom.ParseInbound(plain)
	if err != nil {
		h.log.Warn("回调解析失败", "err", err, "body", string(plain))
		http.Error(w, "parse failed", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	out, err := h.svc.Handle(ctx, msg)
	if err != nil {
		h.log.Error("处理回调失败", "err", err, "from", msg.FromUserName, "event", msg.Event)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	if out.ChatID != "" && len(out.Cards) > 0 {
		chatID := out.ChatID
		cards := out.Cards
		go h.sendCards(chatID, cards)
	}
	if out.ReplyText == "" {
		w.WriteHeader(http.StatusOK)
		return
	}
	resp, err := h.encryptedReply(plain, corpID, out.ReplyText)
	if err != nil {
		h.log.Error("加密回复失败", "err", err)
		http.Error(w, "encrypt failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	_, _ = w.Write([]byte(resp))
}

func (h *Callback) sendCards(chatID string, cards []wecom.Card) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, c := range cards {
		if err := h.sender.SendCard(ctx, chatID, c); err != nil {
			h.log.Error("发送卡片失败", "chat_id", chatID, "err", err)
		}
	}
}

func (h *Callback) encryptedReply(inboundXML []byte, corpID, text string) (string, error) {
	var in struct {
		ToUserName   string `xml:"ToUserName"`
		FromUserName string `xml:"FromUserName"`
	}
	if err := xml.Unmarshal(inboundXML, &in); err != nil {
		return "", err
	}
	reply := fmt.Sprintf(
		"<xml><ToUserName><![CDATA[%s]]></ToUserName><FromUserName><![CDATA[%s]]></FromUserName><CreateTime>%d</CreateTime><MsgType><![CDATA[text]]></MsgType><Content><![CDATA[%s]]></Content></xml>",
		cdata(in.FromUserName), cdata(in.ToUserName), time.Now().Unix(), cdata(text))
	encrypted, err := wecom.Encrypt(h.cfg.AESKey, []byte(reply), corpID)
	if err != nil {
		return "", err
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := randomNonce()
	sig := wecom.Signature(h.cfg.Token, ts, nonce, encrypted)
	return fmt.Sprintf(
		"<xml><Encrypt><![CDATA[%s]]></Encrypt><MsgSignature><![CDATA[%s]]></MsgSignature><TimeStamp>%s</TimeStamp><Nonce><![CDATA[%s]]></Nonce></xml>",
		encrypted, sig, ts, nonce), nil
}

func signatureParam(msgSignature, signature string) string {
	if msgSignature != "" {
		return msgSignature
	}
	return signature
}

func cdata(s string) string {
	return strings.ReplaceAll(s, "]]>", "]]]]><![CDATA[>")
}

func randomNonce() string {
	var b [10]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return hex.EncodeToString(b[:])
}
