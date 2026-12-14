package web

import (
	"embed"
	"html/template"
	"net/http"
	"strings"

	"github.com/dustin/go-humanize"
	"github.com/jo3qma/ocr-mng/internal/ocr"
	"github.com/jo3qma/ocr-mng/internal/store"
	"github.com/jo3qma/ocr-mng/internal/version"
	"github.com/jo3qma/ocr-mng/internal/web/i18n"
)

//go:embed templates/*.html
var pagesFS embed.FS

type summaryRow struct {
	Label string
	Value string
}

type summaryView struct {
	Visible       bool
	BudgetWarning bool
	Rows          []summaryRow
}

func buildSummaryView(loc i18n.Localizer, s ocr.Summary) summaryView {
	if !s.Present() {
		return summaryView{}
	}
	v := summaryView{Visible: true}
	if s.BudgetExceeded != nil && *s.BudgetExceeded {
		v.BudgetWarning = true
	}
	addInt := func(key string, n *int) {
		if n == nil {
			return
		}
		v.Rows = append(v.Rows, summaryRow{Label: loc.T(key), Value: humanize.Comma(int64(*n))})
	}
	addInt64 := func(key string, n *int64) {
		if n == nil {
			return
		}
		v.Rows = append(v.Rows, summaryRow{Label: loc.T(key), Value: humanize.Comma(*n)})
	}
	addInt("run_detail.summary.files_reviewed", s.FilesReviewed)
	addInt("run_detail.summary.comments", s.Comments)
	addInt64("run_detail.summary.total_tokens", s.TotalTokens)
	addInt64("run_detail.summary.input_tokens", s.InputTokens)
	addInt64("run_detail.summary.output_tokens", s.OutputTokens)
	addInt64("run_detail.summary.cache_read_tokens", s.CacheReadTokens)
	if elapsed := strings.TrimSpace(s.Elapsed); elapsed != "" {
		v.Rows = append(v.Rows, summaryRow{Label: loc.T("run_detail.summary.elapsed"), Value: elapsed})
	}
	return v
}

var baseTemplateFuncs = template.FuncMap{
	"selected": func(got, want string) template.HTMLAttr {
		if got == want || (got == "" && want == "github") || (got == "" && want == "inline") {
			return `selected`
		}
		return ""
	},
	"selectedInt": func(got, want int64) template.HTMLAttr {
		if got == want {
			return `selected`
		}
		return ""
	},
	"checked": func(v bool) template.HTMLAttr {
		if v {
			return `checked`
		}
		return ""
	},
	"defaultStr": func(v, fallback string) string {
		if v == "" {
			return fallback
		}
		return v
	},
	"shortSHA": version.ShortCommit,
	"add": func(a, b int) int { return a + b },
}

var pageTemplates = template.Must(
	template.New("").Funcs(localeTemplateFuncs(i18n.New("ja"))).ParseFS(pagesFS, "templates/*.html"),
)

func localeTemplateFuncs(loc i18n.Localizer) template.FuncMap {
	f := make(template.FuncMap, len(baseTemplateFuncs)+4)
	for k, v := range baseTemplateFuncs {
		f[k] = v
	}
	f["formatTimeDetail"] = formatTimeDetail
	f["formatTimeList"] = func(v any) template.HTML { return formatTimeList(v, loc) }
	f["statusLabel"] = func(status string) string { return statusLabel(loc, status) }
	f["triggerLabel"] = func(kind string) string { return triggerLabel(loc, kind) }
	f["statusChipColor"] = statusChipColor
	f["runPrimaryLabel"] = func(run store.ReviewRun) string { return runPrimaryLabel(run) }
	f["joinMeta"] = joinMetaParts
	f["runStackMeta"] = func(run store.ReviewRun) string { return runStackMeta(run, loc) }
	f["reqData"] = func(required bool) string {
		if required {
			return "true"
		}
		return "false"
	}
	f["reqText"] = func(required bool) string {
		if required {
			return loc.T("common.required")
		}
		return loc.T("common.optional")
	}
	f["runsNavHref"] = runsNavHref
	return f
}

func statusChipColor(status string) string {
	switch status {
	case "success":
		return "green"
	case "failed":
		return "red"
	case "running":
		return "blue"
	case "pending":
		return "yellow"
	default:
		return "gray"
	}
}

type pageLocalizer interface {
	PageLocalizer() i18n.Localizer
}

func pageFromData(data any) i18n.Localizer {
	if c, ok := data.(pageLocalizer); ok {
		return c.PageLocalizer()
	}
	return i18n.New("ja")
}

func render(w http.ResponseWriter, name string, data any) {
	loc := pageFromData(data)
	tmpl, err := pageTemplates.Clone()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	tmpl = tmpl.Funcs(localeTemplateFuncs(loc))
	var buf strings.Builder
	if err := tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(buf.String()))
}
