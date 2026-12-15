package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jo3qma/ocr-mng/internal/store"
)

const (
	runsPageSize      = 20
	runsSince24h      = "24h"
	runsSince7d       = "7d"
	failedRuns24hPath = "/runs?status=failed&since=24h"
)

var allowedRunStatuses = map[string]struct{}{
	store.RunSkipped:    {},
	store.RunSuperseded: {},
	"success":           {},
	"failed":            {},
	"running":           {},
	"pending":           {},
}

type runsListQuery struct {
	Status string
	RepoID int64
	Page   int
	Since  string
}

func parseRunsListQuery(r *http.Request) runsListQuery {
	q := runsListQuery{Page: 1}
	v := r.URL.Query()
	if st := strings.TrimSpace(v.Get("status")); st != "" {
		if st == "all" {
			q.Status = ""
		} else if _, ok := allowedRunStatuses[st]; ok {
			q.Status = st
		}
	}
	if id, err := strconv.ParseInt(strings.TrimSpace(v.Get("repo")), 10, 64); err == nil && id > 0 {
		q.RepoID = id
	}
	if p, err := strconv.Atoi(strings.TrimSpace(v.Get("page"))); err == nil && p > 0 {
		q.Page = p
	}
	switch strings.TrimSpace(v.Get("since")) {
	case runsSince24h:
		q.Since = runsSince24h
	case runsSince7d:
		q.Since = runsSince7d
	}
	return q
}

func clampRunsPage(page, total int) int {
	if total <= 0 {
		return 1
	}
	pages := (total + runsPageSize - 1) / runsPageSize
	if page < 1 {
		return 1
	}
	if page > pages {
		return pages
	}
	return page
}

func runsListStoreOpts(q runsListQuery) store.ReviewRunListOpts {
	opts := store.ReviewRunListOpts{
		RepoID: q.RepoID,
		Status: q.Status,
	}
	if t := runsFilterSinceTime(q.Since); t != nil {
		opts.Since = t
	}
	return opts
}

func runsFilterSinceTime(since string) *time.Time {
	switch since {
	case runsSince24h:
		t := reviewRunWindowStart()
		return &t
	case runsSince7d:
		t := reviewRunWindow7dStart()
		return &t
	default:
		return nil
	}
}

func runsListURL(q runsListQuery) string {
	v := url.Values{}
	if q.Status != "" {
		v.Set("status", q.Status)
	}
	if q.RepoID > 0 {
		v.Set("repo", strconv.FormatInt(q.RepoID, 10))
	}
	if q.Since != "" {
		v.Set("since", q.Since)
	}
	if q.Page > 1 {
		v.Set("page", strconv.Itoa(q.Page))
	}
	s := v.Encode()
	if s == "" {
		return "/runs"
	}
	return "/runs?" + s
}

func runsListQueryWithPage(q runsListQuery, page int) runsListQuery {
	q.Page = page
	return q
}

type runsRepoOption struct {
	ID    int64
	Label string
}

type runsListView struct {
	Filter         runsListQuery
	Total          int
	Page           int
	TotalPages     int
	RepoOptions    []runsRepoOption
	ShowPager      bool
	ShowTotal      bool
	PrevURL        string
	NextURL        string
	PageItems      []paginationItem
}

func buildRunsListView(q runsListQuery, total int, repos []store.RepoView) runsListView {
	page := clampRunsPage(q.Page, total)
	totalPages := 1
	if total > 0 {
		totalPages = (total + runsPageSize - 1) / runsPageSize
	}
	v := runsListView{
		Filter:    q,
		Total:     total,
		Page:      page,
		TotalPages: totalPages,
		ShowPager: totalPages > 1,
		ShowTotal: total > 0,
	}
	for _, rv := range repos {
		v.RepoOptions = append(v.RepoOptions, runsRepoOption{
			ID:    rv.ID,
			Label: store.RepoDisplayName(rv.Owner, rv.Name),
		})
	}
	if v.ShowPager && page > 1 {
		v.PrevURL = runsListURL(runsListQueryWithPage(q, page-1))
	}
	if v.ShowPager && page < totalPages {
		v.NextURL = runsListURL(runsListQueryWithPage(q, page+1))
	}
	if v.ShowPager {
		v.PageItems = buildPaginationItems(q, page, totalPages)
	}
	return v
}

func runsNavHref(failed24h int) string {
	if failed24h >= 1 {
		return failedRuns24hPath
	}
	return "/runs"
}
