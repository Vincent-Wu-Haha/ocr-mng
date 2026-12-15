package web

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/store"
)

func TestReviewLineLimitSettings(t *testing.T) {
	s, _ := testServerWithRepo(t)
	ctx := t.Context()
	provider, err := s.store.CreateLLMProvider(ctx, store.LLMProvider{Name: "test", ProviderKey: "anthropic", Kind: "builtin", Enabled: true}, "test")
	if err != nil {
		t.Fatal(err)
	}
	model, err := s.store.CreateLLMProviderModel(ctx, store.LLMProviderModel{ProviderID: provider, ModelName: "test", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"poll_interval_seconds": {"60"}, "min_poll_interval_seconds": {"30"}, "max_concurrent_reviews": {"2"}, "review_run_retention_days": {"30"}, "default_llm_pairs": {fmt.Sprintf("%d:%d", provider, model)}, "ui_language": {"en"}}
	check := func(want string) {
		t.Helper()
		rec := pullRequestForm(s, "/settings", nil)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `name="max_changed_lines" type="number" value="`+want+`"`) {
			t.Fatalf("missing review limit %q in settings (status %d)", want, rec.Code)
		}
	}
	check("5000")
	for _, value := range []string{"250", "0", "5000"} {
		form.Set("max_changed_lines", value)
		if rec := pullRequestForm(s, "/settings", form); rec.Code != 303 {
			t.Fatal(rec.Code, rec.Body.String())
		}
		check(value)
		form.Del("max_changed_lines")
		if rec := pullRequestForm(s, "/settings", form); rec.Code != 303 {
			t.Fatal(rec.Code)
		}
		check(value)
	}
	for _, value := range []string{"-1", "1.5", "", "abc", "9999999999999999999999"} {
		form.Set("max_changed_lines", value)
		if rec := pullRequestForm(s, "/settings", form); rec.Code != 400 {
			t.Fatalf("accepted %q: %d", value, rec.Code)
		}
		check("5000")
	}
}
