package web

import (
	"fmt"
	"html/template"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	_ "time/tzdata"

	"github.com/jo3qma/ocr-mng/internal/store"
	"github.com/jo3qma/ocr-mng/internal/web/i18n"
)

const defaultUITimezone = "Asia/Shanghai"

var (
	uiTZ     *time.Location
	uiTZOnce sync.Once
)

func loadUITimezone() *time.Location {
	name := strings.TrimSpace(os.Getenv("RM_TIMEZONE"))
	if name == "" {
		name = defaultUITimezone
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		slog.Warn("invalid RM_TIMEZONE, using default", "value", name, "default", defaultUITimezone, "err", err)
		loc, err = time.LoadLocation(defaultUITimezone)
		if err != nil {
			slog.Warn("fallback timezone unavailable, using fixed UTC+8", "err", err)
			loc = time.FixedZone("CST", 8*60*60)
		}
	}
	if loc == nil {
		loc = time.UTC
	}
	return loc
}

func uiTimezone() *time.Location {
	uiTZOnce.Do(func() {
		uiTZ = loadUITimezone()
	})
	return uiTZ
}

// resetUITimezone clears the cached zone (tests only).
func resetUITimezone() {
	uiTZOnce = sync.Once{}
	uiTZ = nil
}

func coerceTime(v any) (time.Time, bool) {
	switch t := v.(type) {
	case time.Time:
		if t.IsZero() {
			return time.Time{}, false
		}
		return t, true
	case *time.Time:
		if t == nil || t.IsZero() {
			return time.Time{}, false
		}
		return *t, true
	default:
		return time.Time{}, false
	}
}

func formatTimeDetail(v any) string {
	t, ok := coerceTime(v)
	if !ok {
		return ""
	}
	loc := uiTimezone()
	return t.In(loc).Format("2006-01-02 15:04 MST")
}

func formatTimeList(v any, loc i18n.Localizer) template.HTML {
	t, ok := coerceTime(v)
	if !ok {
		return ""
	}
	zone := uiTimezone()
	inZone := t.In(zone)
	full := inZone.Format("2006-01-02 15:04 MST")
	rel := relativeTimePhrase(time.Now(), t, loc.Lang())
	dt := t.UTC().Format(time.RFC3339)
	return template.HTML(fmt.Sprintf(
		`<time datetime="%s" title="%s">%s</time>`,
		template.HTMLEscapeString(dt),
		template.HTMLEscapeString(full),
		template.HTMLEscapeString(rel),
	))
}

func relativeTimePhrase(now, t time.Time, lang string) string {
	if !t.Before(now) {
		if lang == "en" {
			return "just now"
		}
		return "たった今"
	}
	d := now.Sub(t)
	if lang == "en" {
		return englishRelative(d)
	}
	return japaneseRelative(d)
}

func japaneseRelative(d time.Duration) string {
	if d < time.Minute {
		return "たった今"
	}
	if d < time.Hour {
		return fmt.Sprintf("%d分前", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%d時間前", int(d.Hours()))
	}
	days := int(d.Hours() / 24)
	if days < 30 {
		return fmt.Sprintf("%d日前", days)
	}
	months := days / 30
	if months < 12 {
		return fmt.Sprintf("%dか月前", months)
	}
	years := days / 365
	if years < 1 {
		return fmt.Sprintf("%dか月前", months)
	}
	return fmt.Sprintf("%d年前", years)
}

func englishRelative(d time.Duration) string {
	if d < time.Minute {
		return "just now"
	}
	if d < time.Hour {
		n := int(d.Minutes())
		if n == 1 {
			return "1 minute ago"
		}
		return fmt.Sprintf("%d minutes ago", n)
	}
	if d < 24*time.Hour {
		n := int(d.Hours())
		if n == 1 {
			return "1 hour ago"
		}
		return fmt.Sprintf("%d hours ago", n)
	}
	days := int(d.Hours() / 24)
	if days == 1 {
		return "1 day ago"
	}
	if days < 30 {
		return fmt.Sprintf("%d days ago", days)
	}
	months := days / 30
	if months == 1 {
		return "1 month ago"
	}
	if months < 12 {
		return fmt.Sprintf("%d months ago", months)
	}
	years := days / 365
	if years == 1 {
		return "1 year ago"
	}
	return fmt.Sprintf("%d years ago", years)
}

func statusLabel(loc i18n.Localizer, status string) string {
	key := "status." + status
	if s := loc.T(key); s != key {
		return s
	}
	return status
}

func triggerLabel(loc i18n.Localizer, kind string) string {
	key := "trigger." + kind
	if s := loc.T(key); s != key {
		return s
	}
	return kind
}

func joinMetaParts(parts ...string) string {
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

func runStackMeta(run store.ReviewRun, loc i18n.Localizer) string {
	var parts []string
	if d := run.LLMDisplay(); d != "" {
		parts = append(parts, d)
	}
	if t := triggerLabel(loc, run.TriggerKind); t != "" {
		parts = append(parts, t)
	}
	if t, ok := coerceTime(run.StartedAt); ok {
		parts = append(parts, relativeTimePhrase(time.Now(), t, loc.Lang()))
	}
	return joinMetaParts(parts...)
}

func reviewRunWindowStart() time.Time {
	return time.Now().Add(-24 * time.Hour).UTC()
}

func reviewRunWindow7dStart() time.Time {
	return time.Now().Add(-7 * 24 * time.Hour).UTC()
}
