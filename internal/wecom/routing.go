package wecom

import "context"

// RoutingSender 按群选择 Webhook：优先群内配置，其次回退全局 WECOM_WEBHOOK_URL。
type RoutingSender struct {
	fallback string
	resolve  func(ctx context.Context, chatID string) (string, error)
	webhook  *WebhookSender
}

// NewRoutingSender resolve 返回空字符串时使用全局兜底 Webhook。
func NewRoutingSender(fallback string, resolve func(ctx context.Context, chatID string) (string, error)) *RoutingSender {
	return &RoutingSender{
		fallback: fallback,
		resolve:  resolve,
		webhook:  NewWebhookSender(""),
	}
}

func (s *RoutingSender) SendText(ctx context.Context, chatID, content string, mentions []string) error {
	url, err := s.urlFor(ctx, chatID)
	if err != nil {
		return err
	}
	return s.webhook.SendTextTo(ctx, url, content, mentions)
}

func (s *RoutingSender) SendCard(ctx context.Context, chatID string, card Card) error {
	url, err := s.urlFor(ctx, chatID)
	if err != nil {
		return err
	}
	return s.webhook.SendCardTo(ctx, url, card)
}

func (s *RoutingSender) urlFor(ctx context.Context, chatID string) (string, error) {
	if s.resolve != nil && chatID != "" {
		url, err := s.resolve(ctx, chatID)
		if err != nil {
			return "", err
		}
		if url != "" {
			return url, nil
		}
	}
	return s.fallback, nil
}
