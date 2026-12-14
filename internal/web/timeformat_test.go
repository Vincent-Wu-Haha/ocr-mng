package web

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jo3qma/ocr-mng/internal/web/i18n"
)

func TestUITimezoneDefaultAndUTC(t *testing.T) {
	t.Cleanup(resetUITimezone)
	started := time.Date(2026, 12, 14, 3, 22, 8, 0, time.UTC)
	t.Setenv("RM_TIMEZONE", "")
	resetUITimezone()
	if got := uiTimezone().String(); got != "Asia/Shanghai" {
		t.Fatalf("default zone: %q", got)
	}

	if got := formatTimeDetail(&started); got != "2026-12-14 11:22 CST" {
		t.Fatalf("default detail: %q", got)
	}
	list := string(formatTimeList(started, i18n.New("en")))
	if !strings.Contains(list, `title="2026-12-14 11:22 CST"`) || !strings.Contains(list, `datetime="2026-12-14T03:22:08Z"`) {
		t.Fatalf("default list: %q", list)
	}

	t.Setenv("RM_TIMEZONE", "UTC")
	resetUITimezone()
	if got := formatTimeDetail(started); got != "2026-12-14 03:22 UTC" {
		t.Fatalf("UTC detail: %q", got)
	}
}

func TestUITimezoneInvalidFallsBack(t *testing.T) {
	t.Cleanup(resetUITimezone)
	var buf bytes.Buffer
	h := slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})
	old := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(old) })

	t.Setenv("RM_TIMEZONE", "Not/AZone")
	resetUITimezone()
	if got := uiTimezone().String(); got != "Asia/Shanghai" {
		t.Fatalf("fallback zone: %q", got)
	}
	if !strings.Contains(buf.String(), "invalid RM_TIMEZONE") {
		t.Fatalf("expected warn log, got %q", buf.String())
	}
}

func TestFormatTimeDetailJST(t *testing.T) {
	t.Setenv("RM_TIMEZONE", "Asia/Tokyo")
	resetUITimezone()
	utc := time.Date(2026, 12, 10, 22, 5, 0, 0, time.UTC)
	if got := formatTimeDetail(utc); got != "2026-12-11 07:05 JST" {
		t.Fatalf("detail: %q", got)
	}
	if got := formatTimeDetail(nil); got != "" {
		t.Fatalf("nil: %q", got)
	}
	if got := formatTimeDetail(time.Time{}); got != "" {
		t.Fatalf("zero: %q", got)
	}
}

func TestFormatTimeListRelativeJapanese(t *testing.T) {
	t.Setenv("RM_TIMEZONE", "Asia/Tokyo")
	resetUITimezone()
	loc := i18n.New("ja")
	started := time.Now().Add(-5 * time.Minute)
	html := string(formatTimeList(started, loc))
	if !strings.Contains(html, "<time ") || !strings.Contains(html, "5分前") {
		t.Fatalf("list html: %q", html)
	}
	wantTitle := formatTimeDetail(started)
	if !strings.Contains(html, `title="`+wantTitle+`"`) {
		t.Fatalf("title tz: %q want %q", html, wantTitle)
	}
	if formatTimeList((*time.Time)(nil), loc) != "" {
		t.Fatal("pending should be empty")
	}
}
