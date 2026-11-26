package wecom

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRoutingSender(t *testing.T) {
	hitsA, hitsB := 0, 0
	newOK := func(counter *int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			*counter++
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
		}))
	}
	serverA := newOK(&hitsA)
	defer serverA.Close()
	serverB := newOK(&hitsB)
	defer serverB.Close()

	sender := NewRoutingSender(serverB.URL, func(_ context.Context, chatID string) (string, error) {
		if chatID == "chat-a" {
			return serverA.URL, nil
		}
		return "", nil
	})

	if err := sender.SendText(context.Background(), "chat-a", "hello", nil); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	if hitsA != 1 || hitsB != 0 {
		t.Fatalf("应命中群配置的 Webhook: a=%d b=%d", hitsA, hitsB)
	}

	if err := sender.SendCard(context.Background(), "chat-b", NewCard("标题", "描述")); err != nil {
		t.Fatalf("发送卡片失败: %v", err)
	}
	if hitsB != 1 {
		t.Fatalf("未配置群应回退全局 Webhook，实际 b=%d", hitsB)
	}

	empty := NewRoutingSender("", nil)
	if err := empty.SendText(context.Background(), "chat", "x", nil); !errors.Is(err, ErrSenderNotConfigured) {
		t.Fatalf("未配置时应返回 ErrSenderNotConfigured，实际 %v", err)
	}
}
