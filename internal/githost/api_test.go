package githost_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/githost"
)

func TestNewClientAuth(t *testing.T) {
	gh := githost.New("github", "https://api.github.com/", "https://github.com/")
	gt := githost.New("gitea", "https://git.example/api/v1/", "https://git.example/")
	if gh.CloneURL("o", "r") == gt.CloneURL("o", "r") {
		t.Fatal("expected different clone URLs per host kind")
	}
}

func TestCloneURLWithoutPAT(t *testing.T) {
	c := githost.New("github", "https://api.github.com", "https://github.com")
	got := c.CloneURL("owner", "repo")
	want := "https://github.com/owner/repo.git"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestListOpenPullRequestsTitleBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/pulls" {
			t.Fatalf("path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{
			"number": 42,
			"title": "Fix bug",
			"body": "Details here",
			"base": {"ref": "main"},
			"head": {"sha": "abc123"},
			"labels": [{"name": "review"}]
		}]`))
	}))
	defer srv.Close()

	c := githost.New("github", srv.URL, "https://github.com")
	prs, err := c.ListOpenPullRequests(context.Background(), "", "o", "r")
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 1 {
		t.Fatalf("len=%d", len(prs))
	}
	pr := prs[0]
	if pr.Number != 42 || pr.Title != "Fix bug" || pr.Body != "Details here" {
		t.Fatalf("pr: %+v", pr)
	}
	if pr.BaseRef != "main" || pr.HeadSHA != "abc123" {
		t.Fatalf("refs: %+v", pr)
	}
	if !slices.Contains(pr.Labels, "review") {
		t.Fatal("expected review label")
	}
}

func TestListOpenPullRequestsGiteaTitleBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("limit") != "100" {
			t.Fatalf("limit param: %q", r.URL.Query().Get("limit"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"number": 1, "title": "T", "body": "", "base": {"ref": "dev"}, "head": {"sha": "deadbeef"}, "labels": []}]`))
	}))
	defer srv.Close()

	c := githost.New("gitea", srv.URL, "https://git.example")
	prs, err := c.ListOpenPullRequests(context.Background(), "", "o", "r")
	if err != nil {
		t.Fatal(err)
	}
	if prs[0].Title != "T" || prs[0].Body != "" {
		t.Fatalf("pr: %+v", prs[0])
	}
}

func TestGetPullRequestOpen(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/pulls/42" {
			t.Fatalf("path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"state": "open",
			"number": 42,
			"title": "Fix bug",
			"body": "Details",
			"base": {"ref": "main"},
			"head": {"sha": "abc123"},
			"labels": [{"name": "review"}]
		}`))
	}))
	defer srv.Close()

	c := githost.New("github", srv.URL, "https://github.com")
	pr, err := c.GetPullRequest(context.Background(), "", "o", "r", 42)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Number != 42 || pr.HeadSHA != "abc123" {
		t.Fatalf("pr: %+v", pr)
	}
}

func TestGetPullRequestClosed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"state": "closed", "number": 7, "title": "", "body": "", "base": {"ref": "main"}, "head": {"sha": "x"}, "labels": []}`))
	}))
	defer srv.Close()

	c := githost.New("github", srv.URL, "https://github.com")
	_, err := c.GetPullRequest(context.Background(), "", "o", "r", 7)
	if err == nil {
		t.Fatal("expected error for closed PR")
	}
}

func TestRemoveLabelGitHubUsesName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/repos/o/r/issues/2/labels/ready-for-review" {
			t.Fatalf("unexpected: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c := githost.New("github", srv.URL, "https://github.com")
	if err := c.RemoveLabel(context.Background(), "pat", "o", "r", 2, "ready-for-review"); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveLabelGiteaUsesNumericID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/copipe/chalk/issues/2/labels":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"id": 17, "name": "ready-for-review"}]`))
		case r.Method == http.MethodDelete && r.URL.Path == "/repos/copipe/chalk/issues/2/labels/17":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	c := githost.New("gitea", srv.URL, "https://gitea.example")
	if err := c.RemoveLabel(context.Background(), "pat", "copipe", "chalk", 2, "ready-for-review"); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveLabelGiteaMissingDoesNotDeleteZero(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/repos/o/r/issues/2/labels" {
			t.Fatalf("unexpected: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id": 1, "name": "other"}]`))
	}))
	defer srv.Close()

	c := githost.New("gitea", srv.URL, "https://gitea.example")
	err := c.RemoveLabel(context.Background(), "pat", "o", "r", 2, "ready-for-review")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestGiteaSubpath(t *testing.T) {
	c := githost.New("gitea", "https://git.example/git/api/v1", "https://git.example/git/")
	if got := c.CloneURL("org", "repo"); got != "https://git.example/git/org/repo.git" {
		t.Fatal(got)
	}
}

func TestGiteaEmptyPullList(t *testing.T) {
	for _, tt := range []struct {
		name, kind          string
		status              int
		metadata            string
		wantLookup, wantErr bool
	}{
		{"empty", "gitea", 404, `{"empty":true}`, true, false},
		{"not empty", "gitea", 404, `{"empty":false}`, true, true},
		{"unverified", "gitea", 404, `{}`, true, true},
		{"forbidden", "gitea", 403, `{"empty":true}`, false, true},
		{"github", "github", 404, `{"empty":true}`, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var lookedUp, initialized bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/git/api/v1/repos/o/r/pulls":
					if !initialized {
						http.Error(w, "not found", tt.status)
						return
					}
					if r.URL.Query().Get("page") == "1" {
						_, _ = w.Write([]byte(`[{"number":7,"head":{"sha":"abc"}}]`))
						return
					}
					_, _ = w.Write([]byte("[]"))
				case "/git/api/v1/repos/o/r":
					lookedUp = true
					_, _ = w.Write([]byte(tt.metadata))
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			c := githost.New(tt.kind, srv.URL+"/git/api/v1", srv.URL+"/git")
			prs, err := c.ListOpenPullRequests(t.Context(), "", "o", "r")
			if (err != nil) != tt.wantErr || lookedUp != tt.wantLookup || len(prs) != 0 {
				t.Fatalf("lookup=%t err=%v prs=%v", lookedUp, err, prs)
			}
			initialized = true
			prs, err = c.ListOpenPullRequests(t.Context(), "", "o", "r")
			if err != nil || len(prs) != 1 || prs[0].Number != 7 {
				t.Fatalf("first PR not detected: %v %v", prs, err)
			}
		})
	}
}
