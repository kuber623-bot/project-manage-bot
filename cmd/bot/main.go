package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kuber623/project-manage-bot/internal/app"
	"github.com/kuber623/project-manage-bot/internal/config"
	"github.com/kuber623/project-manage-bot/internal/notify"
	"github.com/kuber623/project-manage-bot/internal/server"
	"github.com/kuber623/project-manage-bot/internal/store"
	"github.com/kuber623/project-manage-bot/internal/wecom"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("配置加载失败", "err", err)
		os.Exit(1)
	}
	loc, err := time.LoadLocation(cfg.Timezone)
	if err != nil {
		logger.Error("时区加载失败", "err", err)
		os.Exit(1)
	}
	time.Local = loc

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		logger.Error("数据库初始化失败", "err", err)
		os.Exit(1)
	}
	defer func() { _ = st.Close() }()

	sender := wecom.NewRoutingSender(cfg.WebhookURL, func(ctx context.Context, chatID string) (string, error) {
		url, ok, err := st.GetChatWebhook(ctx, chatID)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", nil
		}
		return url, nil
	})
	if cfg.WebhookURL == "" {
		logger.Info("未配置全局 WECOM_WEBHOOK_URL：请在群内粘贴群机器人 Webhook 完成配置")
	}
	var resolver wecom.ContactResolver
	if cfg.ContactSecret != "" {
		resolver = wecom.NewContactClient(cfg.CorpID, cfg.ContactSecret)
	} else {
		logger.Warn("WECOM_CONTACT_SECRET 未配置：负责人将按输入的成员账号处理")
	}

	svc := app.New(st, sender, resolver, cfg.WebhookURL)
	worker := notify.New(st, sender, logger, cfg.DigestTime)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go worker.Run(ctx)

	mux := http.NewServeMux()
	mux.Handle("/callback", server.NewCallback(server.CallbackConfig{
		CorpID: cfg.CorpID,
		Token:  cfg.Token,
		AESKey: cfg.AESKey,
	}, svc, sender, logger))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	srv := &http.Server{Addr: cfg.Addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	logger.Info("服务启动", "addr", cfg.Addr, "db", cfg.DBPath, "digest", cfg.DigestTime, "tz", cfg.Timezone)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("服务异常退出", "err", err)
		os.Exit(1)
	}
}
