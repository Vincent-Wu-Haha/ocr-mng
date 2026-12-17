package web

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jo3qma/ocr-mng/internal/review"
	"github.com/jo3qma/ocr-mng/internal/store"
)

type pullRow struct {
	store.OpenPull
	Key, URL, Notify string
}

type pullPage struct {
	page
	Preview             bool
	Repos               []store.RepoView
	Rows                []pullRow
	RepoID              int64
	Since, Draft, State string
	States              []string
	Eligible            int
}

func pullNotification(cfg store.FeishuHook) string {
	if r := cfg.Route; r != nil {
		if !r.Enabled || (!r.OnSuccess && !r.OnFailure) {
			return "off"
		}
		if !r.OnSuccess {
			return "failure"
		}
		if !r.OnFailure {
			return "success"
		}
		return "both"
	}
	if cfg.URL != "" {
		return "both"
	}
	return "off"
}

func (s *Server) openPulls(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := pullPage{page: s.pageLayout(r, "pulls.title", NavRuns), Preview: r.Method == http.MethodPost,
		States: []string{"pending", "running", "success", "failed", "skipped", "recorded", "stale", "superseded", "label", "disabled"}}
	q := parseRunsListQuery(r)
	v.RepoID, v.Since = q.RepoID, q.Since
	v.Draft, v.State = r.URL.Query().Get("draft"), r.URL.Query().Get("state")
	since := runsFilterSinceTime(v.Since)
	wanted := map[string]bool{}
	if v.Preview {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		if err := r.ParseForm(); err != nil || len(r.PostForm["item"]) == 0 {
			http.Error(w, v.L.T("pulls.choose"), 400)
			return
		}
		for _, key := range r.PostForm["item"] {
			wanted[key] = true
		}
	}
	pulls, err := s.store.ListOpenPulls(ctx)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	v.Repos, err = s.store.ListRepos(ctx)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	hooks, err := s.store.ListFeishu(ctx)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	var revisions []store.Revision
	for _, p := range pulls {
		hook := hooks[p.RepoID]
		link := FormatPullRequestURL(p.WebBase, p.Kind, p.Owner, p.Repo, p.Number)
		// Bind each checkbox to its revision, destination and notification scope.
		// Never put webhook secrets or member IDs in form fields.
		fingerprint := fmt.Sprintf("%d/%d/%s/%s/%s/%v/%s/%+v", p.RepoID, p.Number, p.Head, p.Base, link, p.Draft, hook.URL, hook.Route)
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(fingerprint)))
		if v.Preview {
			if !wanted[key] || !p.Eligible {
				continue
			}
			delete(wanted, key)
			revisions = append(revisions, p.Revision)
		} else {
			if v.RepoID != 0 && v.RepoID != p.RepoID || since != nil && p.UpdatedAt.Before(*since) {
				continue
			}
			if (v.Draft == "draft" && !p.Draft) || (v.Draft == "ready" && p.Draft) {
				continue
			}
			if v.State == "unreviewed" {
				if p.Success == p.Head || p.Status == "pending" || p.Status == "running" {
					continue
				}
			} else if v.State != "" && v.State != p.Status {
				continue
			}
		}
		if p.Eligible {
			v.Eligible++
		}
		v.Rows = append(v.Rows, pullRow{OpenPull: p, Key: key, URL: link, Notify: pullNotification(hook)})
	}
	if len(wanted) > 0 {
		http.Error(w, v.L.T("pulls.changed"), http.StatusConflict)
		return
	}
	if r.URL.Path == "/pulls/backfill" && v.Preview {
		if r.PostFormValue("confirm") != "yes" {
			http.Error(w, v.L.T("pulls.choose"), 400)
			return
		}
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		if err := s.engine.Backfill(ctx, revisions); err != nil {
			if errors.Is(err, review.ErrManualReviewOnly) {
				http.Error(w, v.L.T("review.manual_only"), http.StatusConflict)
				return
			}
			slog.WarnContext(ctx, "backfill rejected", "error", err)
			http.Error(w, v.L.T("pulls.changed"), http.StatusConflict)
			return
		}
		http.Redirect(w, r, "/runs?flash=queued", http.StatusSeeOther)
		return
	}
	render(w, "open_pulls", v)
}
