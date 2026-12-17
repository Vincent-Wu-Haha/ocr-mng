package config

import (
	"strings"
	"testing"
)

func TestWebhookConfig(t *testing.T) {
	t.Setenv("RM_ADMIN_USER", "admin")
	t.Setenv("RM_ADMIN_PASSWORD", "password")
	t.Setenv("RM_ENCRYPTION_KEY", strings.Repeat("0", 32))
	t.Setenv("RM_GITEA_WEBHOOK_HOST_ID", "")
	t.Setenv("RM_GITEA_WEBHOOK_IGNORE_USERS", "")
	t.Setenv("RM_GITEA_WEBHOOK_SECRET", "")
	if cfg, err := Load(); err != nil || cfg.GiteaWebhook.Secret != "" {
		t.Fatal("webhook should be opt in")
	}
	t.Setenv("RM_GITEA_WEBHOOK_SECRET", strings.Repeat("x", 32))
	if _, err := Load(); err == nil {
		t.Fatal("missing host")
	}
	t.Setenv("RM_GITEA_WEBHOOK_HOST_ID", "3")
	if cfg, err := Load(); err != nil || cfg.GiteaWebhook.HostID != 3 || cfg.GiteaWebhook.IgnoreUsers[0] != "code-review-bot" {
		t.Fatal("invalid config")
	}
	t.Setenv("RM_GITEA_WEBHOOK_SECRET", "short")
	if _, err := Load(); err == nil {
		t.Fatal("weak secret")
	}
}
