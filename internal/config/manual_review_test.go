package config_test

import (
	"strings"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/config"
)

func TestManualReviewOnlyConfig(t *testing.T) {
	t.Setenv("RM_ENCRYPTION_KEY", "01234567890123456789012345678901")
	t.Setenv("RM_ADMIN_USER", "admin")
	t.Setenv("RM_ADMIN_PASSWORD", "secret")
	for value, want := range map[string]bool{"": false, "false": false, "true": true} {
		t.Setenv("RM_MANUAL_REVIEW_ONLY", value)
		cfg, err := config.Load()
		if err != nil || cfg.ManualReviewOnly != want {
			t.Fatalf("RM_MANUAL_REVIEW_ONLY=%q: got %v, err=%v", value, cfg.ManualReviewOnly, err)
		}
	}
	t.Setenv("RM_MANUAL_REVIEW_ONLY", "ture")
	if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), "RM_MANUAL_REVIEW_ONLY") {
		t.Fatalf("invalid mode should fail startup: %v", err)
	}
}
