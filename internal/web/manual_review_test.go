package web

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/config"
	"github.com/jo3qma/ocr-mng/internal/review"
	"github.com/jo3qma/ocr-mng/internal/store"
)

func TestManualReviewOnlyRejectsReviewAndBackfill(t *testing.T) {
	ctx := t.Context()
	s, id := testServerWithRepo(t)
	s.engine = review.NewEngine(config.Config{ManualReviewOnly: true}, s.store, nil)
	repo, err := s.store.GetRepo(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	repo.TriggerLabel = store.AutoTrigger
	if err := s.store.UpdateRepo(ctx, repo.Repo, "", false); err != nil {
		t.Fatal(err)
	}
	p := store.OpenPull{Revision: store.Revision{RepoID: id, Number: 5, Head: "abc", Base: "main"}}
	if _, err := s.store.SyncOpenPulls(ctx, repo.Repo, []store.OpenPull{p}); err != nil {
		t.Fatal(err)
	}
	body := pullRequestForm(s, "/pulls", nil).Body.String()
	match := regexp.MustCompile(`name="item" value="([^"]+)"`).FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatal("expected an eligible PR")
	}
	for path, form := range map[string]url.Values{
		fmt.Sprintf("/repos/%d/review", id): {"pr_number": {"5"}},
		"/pulls/backfill":                   {"item": {match[1]}, "confirm": {"yes"}},
	} {
		got := pullRequestForm(s, path, form)
		if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "RM_MANUAL_REVIEW_ONLY") {
			t.Fatalf("%s: %d %s", path, got.Code, got.Body.String())
		}
	}
	if runs, err := s.store.ListReviewRuns(ctx, id, 10); err != nil || len(runs) != 0 {
		t.Fatal(runs, err)
	}
}
