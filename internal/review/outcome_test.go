package review

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/config"
	"github.com/jo3qma/ocr-mng/internal/githost"
	"github.com/jo3qma/ocr-mng/internal/ocr"
	"github.com/jo3qma/ocr-mng/internal/store"
)

func TestUnpublishedReview(t *testing.T) {
	for _, tc := range []struct {
		name, body, status, reason string
		code                       int
	}{
		{"merged", `{"number":1,"state":"closed","merged":true}`, store.RunSkipped, "merged", 200},
		{"closed", `{"number":1,"state":"closed"}`, store.RunSkipped, "closed", 200},
		{"updated", `{"number":1,"state":"open","head":{"sha":"new"}}`, store.RunSuperseded, "changed", 200},
		{"malformed", `{"number":1,"state":"open"}`, "failed", "missing head", 200},
		{"unknown", `{}`, "failed", "invalid", 200},
		{"denied", `{"message":"pull request closed"}`, "failed", "403", 403},
		{"missing", `{}`, "failed", "404", 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/repos/team/app/pulls/1" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(tc.code)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()
			st, err := store.Open(t.TempDir()+"/test.db", make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			host, err := st.CreateGitHost(ctx, store.GitHost{Name: "test", Kind: "gitea", APIBaseURL: srv.URL, WebBaseURL: srv.URL}, "pat")
			if err != nil {
				t.Fatal(err)
			}
			repo := store.Repo{Owner: "team", Name: "app", GitHostID: host, Enabled: true, TriggerLabel: store.AutoTrigger, DefaultBranch: "main", CommentMode: "comment"}
			repo.ID, err = st.CreateRepo(ctx, repo, "")
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := st.QueueRevision(ctx, repo.ID, 1, "old", "main"); err != nil || !ok {
				t.Fatal(ok, err)
			}
			run, ok, err := st.ClaimNextPendingReviewRun(ctx)
			if err != nil || !ok {
				t.Fatal(ok, err)
			}
			e := NewEngine(config.Config{}, st, nil)
			e.running.Store(1)
			e.runReview(run)
			got, err := st.GetReviewRun(ctx, run.ID)
			if err != nil || got.Status != tc.status || got.FinishedAt == nil || !strings.Contains(got.ErrorMessage, tc.reason) {
				t.Fatalf("queued run: %+v, %v", got, err)
			}
			_, err = e.publishAuto(ctx, githost.New("gitea", srv.URL, srv.URL), "pat", store.RepoView{Repo: repo}, &run, store.AutoState{}, "main", ocr.Result{Status: "complete"}, "Chinese")
			if err == nil || unpublishedStatus(err) != tc.status || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("after OCR: %v", err)
			}
			if state, err := st.AutoState(ctx, repo.ID, 1); err != nil || state.Head != "" {
				t.Fatalf("advanced diff base: %+v, %v", state, err)
			}
			if ok, err := st.QueueRevision(ctx, repo.ID, 1, "new", "main"); err != nil || !ok {
				t.Fatal("new head blocked", err)
			}
		})
	}
}

func TestFailureTextDoesNotForwardRawLogs(t *testing.T) {
	for _, tc := range []struct{ msg, want string }{
		{"fetch PR: git host API HTTP 403 GET https://private", "权限不足（HTTP 403）"},
		{"ocr review: 429 Too Many Requests (status code: 429)", "HTTP 429"},
		{"ocr review: context deadline exceeded", "请求超时"},
		{"ocr review: HTTP 408", "请求超时（HTTP 408）"},
		{"mirror fetch: connection refused", "更新仓库镜像时连接被拒绝"},
		{"llm: llm rotation set is empty", "尚未配置审查模型"},
		{"ocr review: budget exceeded", "超出审查预算"},
		{"unexpected failure", "详见运行记录"},
	} {
		run := store.ReviewRun{ID: 5, Status: "failed", ErrorMessage: tc.msg + "\nAuthorization: Bearer private <at user_id=\"all\">"}
		text := notificationText(run, store.GitHost{})
		if !strings.Contains(text, tc.want) || !strings.Contains(text, "运行 #5") || strings.Contains(text, "private") || strings.Contains(text, "<at") {
			t.Error(text)
		}
	}
}
