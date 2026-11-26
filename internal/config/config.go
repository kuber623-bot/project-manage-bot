package config

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// Config 全部来自环境变量。
type Config struct {
	Addr          string
	DBPath        string
	CorpID        string
	Token         string
	AESKey        string
	ContactSecret string
	WebhookURL    string
	DigestTime    string
	Timezone      string
}

// Load 读取并校验配置，缺少必填项时返回错误。
func Load() (Config, error) {
	cfg := Config{
		Addr:          env("HTTP_ADDR", ":8080"),
		DBPath:        env("DB_PATH", "./data/bot.db"),
		CorpID:        os.Getenv("WECOM_CORP_ID"),
		Token:         os.Getenv("WECOM_ROBOT_TOKEN"),
		AESKey:        os.Getenv("WECOM_ROBOT_AES_KEY"),
		ContactSecret: os.Getenv("WECOM_CONTACT_SECRET"),
		WebhookURL:    os.Getenv("WECOM_WEBHOOK_URL"),
		DigestTime:    env("DIGEST_TIME", "10:00"),
		Timezone:      env("TZ", "Asia/Shanghai"),
	}

	var missing []string
	if cfg.CorpID == "" {
		missing = append(missing, "WECOM_CORP_ID")
	}
	if cfg.Token == "" {
		missing = append(missing, "WECOM_ROBOT_TOKEN")
	}
	if cfg.AESKey == "" {
		missing = append(missing, "WECOM_ROBOT_AES_KEY")
	}
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("缺少必填环境变量: %s", strings.Join(missing, ", "))
	}
	if _, err := time.Parse("15:04", cfg.DigestTime); err != nil {
		return Config{}, fmt.Errorf("DIGEST_TIME 需为 HH:MM 格式，当前值 %q", cfg.DigestTime)
	}
	if _, err := time.LoadLocation(cfg.Timezone); err != nil {
		return Config{}, fmt.Errorf("TZ 时区无效 %q: %w", cfg.Timezone, err)
	}
	return cfg, nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
