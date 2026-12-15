package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func pullFixture(t *testing.T) (*Store, func(string, string) Repo) {
	t.Helper()
	st, err := Open(t.TempDir()+"/db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := t.Context()
	host, err := st.CreateGitHost(ctx, GitHost{Name: "test", Kind: "gitea", APIBaseURL: "https://git.invalid/api/v1", WebBaseURL: "https://git.invalid"}, "pat")
	if err != nil {
		t.Fatal(err)
	}
	return st, func(name, mode string) Repo {
		r := Repo{Owner: "org", Name: name, GitHostID: host, DefaultBranch: "main", CommentMode: "comment", Enabled: true, TriggerLabel: AutoTrigger, InitialPoll: mode}
		id, err := st.CreateRepo(ctx, r, "")
		if err != nil {
			t.Fatal(err)
		}
		r.ID = id
		return r
	}
}

func samplePull(r Repo, n int) OpenPull {
	return OpenPull{Revision: Revision{RepoID: r.ID, Number: n, Head: "abc", Base: "main"}, Title: "Change", Draft: true, UpdatedAt: time.Now().UTC().Truncate(time.Second)}
}

func TestInitialPollAndAtomicBackfill(t *testing.T) {
	st, repo := pullFixture(t)
	ctx := t.Context()
	r := repo("skip", InitialSkip)
	p := samplePull(r, 7)
	if _, err := st.SyncOpenPulls(ctx, r, []OpenPull{p, {}}); err == nil {
		t.Fatal("invalid listing accepted")
	}
	for range 2 {
		if n, err := st.SyncOpenPulls(ctx, r, []OpenPull{p}); err != nil || n != 0 {
			t.Fatal(n, err)
		}
		if ok, err := st.QueueRevision(ctx, r.ID, 7, "abc", "main"); err != nil || ok {
			t.Fatal("baseline requeued", err)
		}
	}
	list, err := st.ListOpenPulls(ctx)
	if err != nil || len(list) != 1 || list[0].Status != "skipped" || !list[0].Eligible || !list[0].Draft || !list[0].UpdatedAt.Equal(p.UpdatedAt) {
		t.Fatalf("%+v %v", list, err)
	}
	stale := p.Revision
	stale.Head = "outdated"
	if err := st.QueueBackfills(ctx, []Revision{p.Revision, stale}); !errors.Is(err, ErrPullChanged) {
		t.Fatal(err)
	}
	if runs, err := st.ListReviewRuns(ctx, 0, 10); err != nil || len(runs) != 0 {
		t.Fatal(runs, err)
	}
	if err := st.QueueBackfills(ctx, []Revision{p.Revision}); err != nil {
		t.Fatal(err)
	}
	if err := st.QueueBackfills(ctx, []Revision{p.Revision}); !errors.Is(err, ErrPullChanged) {
		t.Fatal(err)
	}
	run, ok, err := st.ClaimNextPendingReviewRun(ctx)
	if err != nil || !ok || run.TriggerKind != TriggerBackfill {
		t.Fatal(run, err)
	}
	if err := st.SaveAutoSuccess(ctx, run, nil); err != nil {
		t.Fatal(err)
	}
	run.Status = "success"
	if err := st.UpdateReviewRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := st.QueueBackfills(ctx, []Revision{p.Revision}); !errors.Is(err, ErrPullChanged) {
		t.Fatal(err)
	}
	p.Head = "def"
	if _, err := st.SyncOpenPulls(ctx, r, []OpenPull{p}); err != nil {
		t.Fatal(err)
	}
	list, err = st.ListOpenPulls(ctx)
	if err != nil || len(list) != 1 || list[0].Status != "stale" || list[0].Success != "abc" {
		t.Fatal(list, err)
	}
	if ok, err := st.QueueRevision(ctx, r.ID, 7, p.Head, p.Base); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, err = st.SyncOpenPulls(ctx, r, nil); err != nil {
		t.Fatal(err)
	}
	if list, err = st.ListOpenPulls(ctx); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}

func TestBackfillPriorityAndCap(t *testing.T) {
	st, repo := pullFixture(t)
	ctx := t.Context()
	a, b, c := repo("a", InitialInclude), repo("b", InitialInclude), repo("c", InitialSkip)
	for _, r := range []Repo{a, b} {
		p := samplePull(r, 1)
		if n, err := st.SyncOpenPulls(ctx, r, []OpenPull{p}); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		if ok, err := st.QueueRevision(ctx, r.ID, p.Number, p.Head, p.Base); err != nil || ok {
			t.Fatal(ok, err)
		}
	}
	if _, err := st.SyncOpenPulls(ctx, c, nil); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.QueueRevision(ctx, c.ID, 1, "new", "main"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	claim := func(want int64) ReviewRun {
		t.Helper()
		run, ok, err := st.ClaimNextPendingReviewRun(ctx)
		if err != nil || ok != (want != 0) || run.RepoID != want {
			t.Fatal(run, err)
		}
		return run
	}
	claim(c.ID)
	first := claim(a.ID)
	claim(0)
	if ok, err := st.QueueRevision(ctx, a.ID, 2, "xyz", "main"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	claim(0)
	first.Status = "failed"
	if err := st.UpdateReviewRun(ctx, first); err != nil {
		t.Fatal(err)
	}
	claim(a.ID)
	claim(b.ID)
}

func TestConcurrentBatch(t *testing.T) {
	st, repo := pullFixture(t)
	r := repo("a", InitialSkip)
	p := samplePull(r, 9)
	ctx := context.Background()
	if _, err := st.SyncOpenPulls(ctx, r, []OpenPull{p}); err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 5)
	for range 5 {
		go func() { results <- st.QueueBackfills(ctx, []Revision{p.Revision}) }()
	}
	count := 0
	for range 5 {
		err := <-results
		if err == nil {
			count++
		} else if !errors.Is(err, ErrPullChanged) {
			t.Fatal(err)
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
}

func TestUpgradePreservesExistingRunsAndRecordedHeads(t *testing.T) {
	ctx := t.Context()
	path := t.TempDir() + "/old.db"
	key := make([]byte, 32)
	st, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	host, err := st.CreateGitHost(ctx, GitHost{Name: "test", Kind: "gitea", APIBaseURL: "https://test/api", WebBaseURL: "https://test"}, "pat")
	if err != nil {
		t.Fatal(err)
	}
	r := Repo{Owner: "org", Name: "app", GitHostID: host, TriggerLabel: AutoTrigger, CommentMode: "comment", Enabled: true, DefaultBranch: "main"}
	r.ID, err = st.CreateRepo(ctx, r, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.db.Exec(`DROP TABLE open_pulls; DROP TABLE initial_polls;
 ALTER TABLE review_runs DROP COLUMN is_backfill;
 INSERT INTO auto_review_state(repo_id,pr_number,last_attempt) VALUES(1,7,'abc')`); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.QueueRevision(ctx, r.ID, 2, "sha", "main"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if n, err := st.SyncOpenPulls(ctx, r, []OpenPull{samplePull(r, 7)}); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	items, err := st.ListOpenPulls(ctx)
	if err != nil || len(items) != 1 || items[0].Status != "recorded" || !items[0].Eligible {
		t.Fatal(items, err)
	}
	if ok, err := st.QueueRevision(ctx, r.ID, 7, "abc", "main"); err != nil || ok {
		t.Fatal(ok, err)
	}
	if _, err = st.db.Exec("UPDATE review_runs SET created_at='2020-01-01T00:00:00Z'"); err != nil {
		t.Fatal(err)
	}
	if n, err := st.PurgeOldReviewRuns(ctx, 1); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if run, ok, err := st.ClaimNextPendingReviewRun(ctx); err != nil || !ok || run.PRNumber != 2 || run.TriggerKind != "label" {
		t.Fatal(run, ok, err)
	}
}

func TestExcludedPullNeverQueues(t *testing.T) {
	st, repo := pullFixture(t)
	ctx := t.Context()
	r := repo("app", InitialInclude)
	p := samplePull(r, 21)
	if _, err := st.db.ExecContext(ctx, "INSERT INTO review_exclusions(repo_id,pr_number) VALUES(?,?)", r.ID, p.Number); err != nil {
		t.Fatal(err)
	}
	for _, head := range []string{"first", "second"} {
		p.Head = head
		if n, err := st.SyncOpenPulls(ctx, r, []OpenPull{p}); err != nil || n != 0 {
			t.Fatal(n, err)
		}
		if ok, err := st.QueueRevision(ctx, r.ID, p.Number, head, p.Base); err != nil || ok {
			t.Fatal("automatic review", ok, err)
		}
		if err := st.QueueBackfills(ctx, []Revision{p.Revision}); !errors.Is(err, ErrPullChanged) {
			t.Fatal("backfill", err)
		}
		for _, trigger := range []string{"manual", "label"} {
			run := ReviewRun{RepoID: r.ID, PRNumber: p.Number, HeadSHA: head, BaseRef: p.Base, TriggerKind: trigger}
			_, ok, err := st.CreatePendingReviewRunIfAbsent(ctx, run)
			if ok || (err != nil) != (trigger == "manual") {
				t.Fatal(trigger, ok, err)
			}
		}
		list, err := st.ListOpenPulls(ctx)
		if err != nil || len(list) != 1 || list[0].Eligible || list[0].Status != "skipped" {
			t.Fatal(list, err)
		}
		if _, err := st.SyncOpenPulls(ctx, r, nil); err != nil {
			t.Fatal(err)
		}
	}
	other := repo("other", InitialInclude)
	for _, rev := range []Revision{{r.ID, 22, "first", "main"}, {other.ID, 21, "first", "main"}} {
		if ok, err := st.QueueRevision(ctx, rev.RepoID, rev.Number, rev.Head, rev.Base); err != nil || !ok {
			t.Fatal(rev, err)
		}
	}
}

func TestTimedOutRevisionDoesNotRequeue(t *testing.T) {
	st, repo := pullFixture(t)
	ctx := t.Context()
	r := repo("app", InitialSkip)
	if ok, err := st.QueueRevision(ctx, r.ID, 1, "first", "main"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	run, ok, err := st.ClaimNextPendingReviewRun(ctx)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	run.Status, run.ErrorMessage = "failed", "ocr review: context deadline exceeded"
	if err := st.UpdateReviewRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if ok, err := st.QueueRevision(ctx, r.ID, 1, "first", "main"); err != nil || ok {
			t.Fatal(ok, err)
		}
	}
	if ok, err := st.QueueRevision(ctx, r.ID, 1, "second", "main"); err != nil || !ok {
		t.Fatal(ok, err)
	}
}
