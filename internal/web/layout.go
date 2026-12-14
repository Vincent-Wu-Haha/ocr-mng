package web

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/jo3qma/ocr-mng/internal/store"
	"github.com/jo3qma/ocr-mng/internal/version"
	"github.com/jo3qma/ocr-mng/internal/web/i18n"
)

// Nav section ids for layout highlighting.
const (
	NavDashboard = "dashboard"
	NavRuns      = "runs"
	NavRepos     = "repos"
	NavHosts     = "hosts"
	NavLLM       = "llm"
	NavSettings  = "settings"
	NavFeishu    = "feishu"
)

type breadcrumbItem struct {
	Label string
	Href  string
}

func (s *Server) withLayout(r *http.Request, p page, nav string) page {
	p.NavActive = nav
	ctx := r.Context()
	since := reviewRunWindowStart()
	if n, err := s.store.CountReviewRunsByStatusSince(ctx, "failed", since); err == nil {
		p.FailedRuns24h = n
	}
	p.VersionFooter = version.ReviewManager()
	return p
}

// FormatPullRequestURL builds a browser URL for a pull request on the Git host.
func FormatPullRequestURL(webBase, kind, owner, name string, prNumber int) string {
	base := FormatRepoURL(webBase, owner, name)
	if base == "" || prNumber <= 0 {
		return ""
	}
	segment := "pull"
	if strings.EqualFold(strings.TrimSpace(kind), "gitea") {
		segment = "pulls"
	}
	return fmt.Sprintf("%s/%s/%d", base, segment, prNumber)
}

func runPrimaryLabel(run store.ReviewRun) string {
	d := run.RepoDisplay()
	if run.PRNumber > 0 {
		return fmt.Sprintf("%s #%d", d, run.PRNumber)
	}
	return d
}

func repoEditTitle(loc i18n.Localizer, owner, name string) string {
	return fmt.Sprintf("%s/%s%s", owner, name, loc.T("repo.edit_title_suffix"))
}

func runDetailBreadcrumbs(loc i18n.Localizer, run store.ReviewRun) []breadcrumbItem {
	crumbs := []breadcrumbItem{
		{Label: loc.T("nav.runs"), Href: "/runs"},
		{Label: run.RepoDisplay(), Href: ""},
	}
	if run.PRNumber > 0 {
		crumbs = append(crumbs, breadcrumbItem{Label: fmt.Sprintf("#%d", run.PRNumber), Href: ""})
	}
	return crumbs
}
