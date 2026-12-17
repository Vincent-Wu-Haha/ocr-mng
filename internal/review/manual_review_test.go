package review

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/config"
	"github.com/jo3qma/ocr-mng/internal/store"
)

func TestManualReviewOnlyPausesQueueAndPolling(t *testing.T) {
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected Git request to %s", r.URL.Path)
		http.Error(w, "unexpected request", http.StatusBadRequest)
	}))
	defer srv.Close()
	st, err := store.Open(t.TempDir()+"/rm.db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	host, err := st.CreateGitHost(ctx, store.GitHost{Name: "git", Kind: "gitea", APIBaseURL: srv.URL, WebBaseURL: srv.URL}, "pat")
	if err != nil {
		t.Fatal(err)
	}
	repo, err := st.CreateRepo(ctx, store.Repo{GitHostID: host, Owner: "team", Name: "app", DefaultBranch: "main", Enabled: true, TriggerLabel: store.AutoTrigger, CommentMode: "comment"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := st.QueueRevision(ctx, repo, 1, "a", "main"); err != nil || !ok {
		t.Fatal(ok, err)
	}

	e := NewEngine(config.Config{ManualReviewOnly: true}, st, nil)
	e.Dispatch(ctx)
	e.pollAll(ctx)
	if err := e.ScheduleReview(ctx, ScheduleRequest{RepoID: repo, PRNumber: 2, TriggerKind: "manual"}); !errors.Is(err, ErrManualReviewOnly) {
		t.Fatalf("manual request: %v", err)
	}
	if err := e.Backfill(ctx, []store.Revision{{RepoID: repo, Number: 3, Head: "b", Base: "main"}}); !errors.Is(err, ErrManualReviewOnly) {
		t.Fatalf("backfill: %v", err)
	}
	if r, err := st.GetRepo(ctx, repo); err != nil || r.LastPolledAt != nil {
		t.Fatalf("last poll = %v, err=%v", r.LastPolledAt, err)
	}
	if runs, err := st.ListReviewRuns(ctx, repo, 10); err != nil || len(runs) != 1 || runs[0].Status != "pending" || runs[0].PRNumber != 1 {
		t.Fatalf("pending queue changed: %+v, err=%v", runs, err)
	}
}
