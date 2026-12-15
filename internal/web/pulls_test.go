package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jo3qma/ocr-mng/internal/config"
	"github.com/jo3qma/ocr-mng/internal/review"
	"github.com/jo3qma/ocr-mng/internal/store"
)

func pullRequestForm(s *Server, path string, form url.Values) *httptest.ResponseRecorder {
	method := http.MethodGet
	if form != nil {
		method = http.MethodPost
	}
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth("admin", "admin")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestPullsPreviewAndLatestRevision(t *testing.T) {
	ctx := t.Context()
	s, id := testServerWithRepo(t)
	var state atomic.Value
	state.Store("closed")
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"state":"%s","number":5,"head":{"sha":"abc"},"base":{"ref":"main"}}`, state.Load().(string))
	}))
	defer fake.Close()
	s.engine = review.NewEngine(config.Config{DataDir: s.dataDir}, s.store, nil)
	repo, err := s.store.GetRepo(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	host, err := s.store.GetGitHost(ctx, repo.GitHostID)
	if err != nil {
		t.Fatal(err)
	}
	host.APIBaseURL = fake.URL
	host.WebBaseURL = "https://example.test/git"
	host.Kind = "gitea"
	if err = s.store.UpdateGitHost(ctx, host, "", false); err != nil {
		t.Fatal(err)
	}
	repo.TriggerLabel = store.AutoTrigger
	if err = s.store.UpdateRepo(ctx, repo.Repo, "", false); err != nil {
		t.Fatal(err)
	}
	p := store.OpenPull{Revision: store.Revision{RepoID: id, Number: 5, Head: "abc", Base: "main"}, Title: "Fix <script>XSS</script>", Draft: true, UpdatedAt: time.Now()}
	if _, err = s.store.SyncOpenPulls(ctx, repo.Repo, []store.OpenPull{p}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/pulls/backfill", nil))
	if rec.Code != 401 {
		t.Fatal(rec.Code)
	}
	for _, query := range []string{"draft=ready", "repo=234", "state=success"} {
		if strings.Contains(pullRequestForm(s, "/pulls?"+query, nil).Body.String(), "#5</a>") {
			t.Fatal(query)
		}
	}
	rec = pullRequestForm(s, "/pulls?draft=draft&state=unreviewed&since=7d", nil)
	body := rec.Body.String()
	match := regexp.MustCompile(`name="item" value="([^"]+)"`).FindStringSubmatch(body)
	if rec.Code != 200 || len(match) != 2 || !strings.Contains(body, "https://example.test/git/acme/app/pulls/5") || strings.Contains(body, "<script>XSS") {
		t.Fatal(rec.Code, body[:min(300, len(body))])
	}
	form := url.Values{"item": {match[1]}}
	rec = pullRequestForm(s, "/pulls/preview", form)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `name="confirm"`) {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if rec = pullRequestForm(s, "/pulls/backfill", form); rec.Code != 400 {
		t.Fatal(rec.Code)
	}
	form.Set("confirm", "yes")
	if got := pullRequestForm(s, "/pulls/backfill", form); got.Code != 409 {
		t.Fatal("closed", got.Code)
	}
	if runs, err := s.store.ListReviewRuns(ctx, 0, 20); err != nil || len(runs) != 0 {
		t.Fatal(runs, err)
	}
	state.Store("open")
	p.Head = "other"
	if _, err = s.store.SyncOpenPulls(ctx, repo.Repo, []store.OpenPull{p}); err != nil {
		t.Fatal(err)
	}
	if got := pullRequestForm(s, "/pulls/backfill", form); got.Code != 409 {
		t.Fatal("stale", got.Code)
	}
	p.Head = "abc"
	if _, err = s.store.SyncOpenPulls(ctx, repo.Repo, []store.OpenPull{p}); err != nil {
		t.Fatal(err)
	}
	if got := pullRequestForm(s, "/pulls/backfill", form); got.Code != 303 {
		t.Fatal(got.Code, got.Body.String())
	}
	waitForEngine(t, s)
	if got := pullRequestForm(s, "/pulls/backfill", form); got.Code != 409 {
		t.Fatal("repeat", got.Code)
	}
	if runs, err := s.store.ListReviewRuns(ctx, 0, 20); err != nil || len(runs) != 1 || runs[0].TriggerKind != store.TriggerBackfill {
		t.Fatal(runs, err)
	}
}

func waitForEngine(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s.engine.RunningReviews() == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("workers still busy")
}

func TestSettingsSaveDispatchesWaitingRepo(t *testing.T) {
	ctx := t.Context()
	s, id := testServerWithRepo(t)
	s.engine = review.NewEngine(config.Config{DataDir: s.dataDir}, s.store, nil)
	started := make(chan string, 2)
	release := make(chan struct{})
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- r.URL.Path
		<-release
		http.NotFound(w, r)
	}))
	defer fake.Close()
	defer func() { close(release); waitForEngine(t, s) }()
	repo, err := s.store.GetRepo(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	host, err := s.store.GetGitHost(ctx, repo.GitHostID)
	if err != nil {
		t.Fatal(err)
	}
	host.APIBaseURL = fake.URL
	if err = s.store.UpdateGitHost(ctx, host, "", false); err != nil {
		t.Fatal(err)
	}
	repo.Name = "second"
	other, err := s.store.CreateRepo(ctx, repo.Repo, "pat")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := s.store.CreateLLMProvider(ctx, store.LLMProvider{Name: "test", ProviderKey: "anthropic", Kind: "builtin", Enabled: true}, "test")
	if err != nil {
		t.Fatal(err)
	}
	model, err := s.store.CreateLLMProviderModel(ctx, store.LLMProviderModel{ProviderID: provider, ModelName: "model", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	save := func(cap string) {
		got := pullRequestForm(s, "/settings", url.Values{"poll_interval_seconds": {"60"}, "min_poll_interval_seconds": {"60"}, "review_run_retention_days": {"30"}, "max_concurrent_reviews": {cap}, "default_llm_pairs": {fmt.Sprintf("%d:%d", provider, model)}})
		if got.Code != 303 {
			t.Fatal(got.Code, got.Body.String())
		}
	}
	save("1")
	for _, rid := range []int64{id, other} {
		if err := s.engine.ScheduleReview(ctx, review.ScheduleRequest{RepoID: rid, PRNumber: 1, HeadSHA: "abc", BaseRef: "main", TriggerKind: "label"}); err != nil {
			t.Fatal(err)
		}
	}
	if n := s.engine.RunningReviews(); n != 1 {
		t.Fatal(n)
	}
	save("2")
	for range 2 {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("not dispatched")
		}
	}
	save("1")
	if n := s.engine.RunningReviews(); n != 2 {
		t.Fatal(n)
	}
}
