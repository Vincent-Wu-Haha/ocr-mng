package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type GiteaWebhook struct {
	HostID      int64
	Secret      string
	IgnoreUsers []string
}

type Config struct {
	GiteaWebhook     GiteaWebhook
	ListenAddr       string
	DataDir          string
	EncryptionKey    []byte
	AdminUser        string
	AdminPassword    string
	OCRBinary        string
	ManualReviewOnly bool
}

func Load() (Config, error) {
	key := os.Getenv("RM_ENCRYPTION_KEY")
	if len(key) < 32 {
		return Config{}, fmt.Errorf("RM_ENCRYPTION_KEY must be at least 32 bytes")
	}
	user := os.Getenv("RM_ADMIN_USER")
	pass := os.Getenv("RM_ADMIN_PASSWORD")
	if user == "" || pass == "" {
		return Config{}, fmt.Errorf("RM_ADMIN_USER and RM_ADMIN_PASSWORD are required")
	}
	manualOnly, err := strconv.ParseBool(envOr("RM_MANUAL_REVIEW_ONLY", "false"))
	if err != nil {
		return Config{}, fmt.Errorf("RM_MANUAL_REVIEW_ONLY must be true or false")
	}
	var hook GiteaWebhook
	if secret := os.Getenv("RM_GITEA_WEBHOOK_SECRET"); secret != "" {
		id, err := strconv.ParseInt(os.Getenv("RM_GITEA_WEBHOOK_HOST_ID"), 10, 64)
		if err != nil || id <= 0 || len(strings.TrimSpace(secret)) < 32 {
			return Config{}, fmt.Errorf("enabling the Gitea webhook requires a positive RM_GITEA_WEBHOOK_HOST_ID and at least 32 bytes in RM_GITEA_WEBHOOK_SECRET")
		}
		hook = GiteaWebhook{HostID: id, Secret: secret, IgnoreUsers: strings.Split(envOr("RM_GITEA_WEBHOOK_IGNORE_USERS", "code-review-bot"), ",")}
	}
	return Config{
		GiteaWebhook:     hook,
		ListenAddr:       envOr("RM_LISTEN_ADDR", ":8080"),
		DataDir:          envOr("RM_DATA_DIR", "/data"),
		EncryptionKey:    []byte(key),
		AdminUser:        user,
		AdminPassword:    pass,
		OCRBinary:        envOr("RM_OCR_BINARY", "ocr"),
		ManualReviewOnly: manualOnly,
	}, nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
