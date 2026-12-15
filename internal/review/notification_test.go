package review

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/feishu"
	"github.com/jo3qma/ocr-mng/internal/ocr"
	"github.com/jo3qma/ocr-mng/internal/store"
)

type notificationTransport func(*http.Request) (*http.Response, error)

func (f notificationTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func notificationStore(t *testing.T) (*store.Store, int64) {
	t.Helper()
	ctx := t.Context()
	st, err := store.Open(t.TempDir()+"/test.db", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	host, err := st.CreateGitHost(ctx, store.GitHost{Name: "demo", Kind: "gitea", APIBaseURL: "https://git.example.org/git/api/v1", WebBaseURL: "https://git.example.org/git"}, "")
	if err != nil {
		t.Fatal(err)
	}
	app := feishu.App{ID: "cli_demo", Secret: "placeholder"}
	if err := st.SaveFeishuApp(ctx, app); err != nil {
		t.Fatal(err)
	}
	return st, host
}

func TestNotifyPerRepository(t *testing.T) {
	ctx := t.Context()
	st, host := notificationStore(t)

	e := Engine{store: st}
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	for _, name := range []string{"first", "second"} {
		id, err := st.CreateRepo(ctx, store.Repo{GitHostID: host, Owner: "team", Name: name, DefaultBranch: "main", TriggerLabel: "@auto", CommentMode: "comment"}, "")
		if err != nil {
			t.Fatal(err)
		}
		route := feishu.Route{AppID: "cli_demo", Enabled: true, ChatID: "oc_" + name, MemberID: "ou_" + name, OnSuccess: name == "first", OnFailure: name == "second", Thread: true, Message: feishu.DefaultMessage, Reply: "{repo} {pr}"}
		if name == "second" {
			route.Message = "{repo} #{pr} {status} {link}"
		}
		if err := st.SaveFeishu(ctx, id, store.FeishuHook{Route: &route}); err != nil {
			t.Fatal(err)
		}
		for _, status := range []string{"success", "failed", "running", store.RunSkipped, store.RunSuperseded} {
			calls := 0
			http.DefaultTransport = notificationTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				raw := `{"code":0}`
				if req.URL.Host != "open.feishu.cn" {
					t.Fatal("unexpected host")
				}
				if calls == 1 {
					if !strings.HasSuffix(req.URL.Path, "/tenant_access_token/internal") {
						t.Fatal("token path")
					}
					raw = `{"code":0,"tenant_access_token":"fake"}`
				} else {
					var m struct {
						Chat    string `json:"receive_id"`
						Content string
					}
					if err := json.NewDecoder(req.Body).Decode(&m); err != nil {
						t.Fatal(err)
					}
					if calls == 2 {
						expected := "结果不完整"
						if status == "failed" {
							expected = "详见运行记录"
						}
						if m.Chat != "oc_"+name || !strings.Contains(m.Content, "/git/team/"+name+"/pulls/42") || !strings.Contains(m.Content, expected) {
							t.Fatal("wrong route or template", m)
						}
						raw = `{"code":0,"data":{"message_id":"om_root"}}`
					} else if !strings.Contains(m.Content, "ou_"+name) || !strings.Contains(m.Content, "team/"+name+" 42") {
						t.Fatal("wrong reply", m)
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
			})
			run, err := st.CreateReviewRun(ctx, store.ReviewRun{RepoID: id, PRNumber: 42, Status: status, HeadSHA: "abc", BaseRef: "main", TriggerKind: "manual"})
			if err != nil {
				t.Fatal(err)
			}
			if err := e.notify(run, nil, nil); err != nil {
				t.Fatal(err)
			}
			want := 0
			if status == "success" && route.OnSuccess || status == "failed" && route.OnFailure {
				want = 3
			}
			if calls != want {
				t.Fatalf("calls %d expected %d", calls, want)
			}
		}
	}
}

func TestFailurePrefersOCRWarningsToToolTrace(t *testing.T) {
	path := t.TempDir() + "/result.json"
	if err := os.WriteFile(path, []byte(`{"status":"partial","message":"Review partially complete","warnings":[{"message":"round 2: LLM completion failed: Rate limit reached for private model"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	run := store.ReviewRun{ID: 44, Status: "failed", OCROutputPath: path, ErrorMessage: "ocr review: [ocr] code_search search_text=receiveTimeout\nError: review incomplete"}
	text := notificationText(run, store.GitHost{})
	if !strings.Contains(text, "限流") || strings.Contains(text, "超时") || strings.Contains(text, "private") {
		t.Fatal(text)
	}
}

func TestNotifyEmptyReview(t *testing.T) {
	ctx := t.Context()
	st, host := notificationStore(t)
	repo, err := st.CreateRepo(ctx, store.Repo{GitHostID: host, Owner: "team", Name: "app", DefaultBranch: "main", TriggerLabel: store.AutoTrigger, CommentMode: "comment"}, "")
	if err != nil {
		t.Fatal(err)
	}
	e := Engine{store: st}
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	const skipped = `{"status":"skipped","summary":{"files_reviewed":0,"comments":0},"comments":[]}`
	for _, tc := range []struct {
		name, status, raw string
		want              int
	}{
		{"empty", "success", skipped, 0},
		{"no supported files", "success", `{"status":"skipped","message":"No supported files changed.","comments":[]}`, 0},
		{"failed run", "failed", skipped, 1},
		{"unknown skip", "success", `{"status":"skipped"}`, 1},
		{"findings", "success", `{"status":"skipped","summary":{"files_reviewed":0,"comments":0},"comments":[{}]}`, 1},
		{"partial", "success", `{"status":"partial","summary":{"files_reviewed":0,"comments":0}}`, 1},
		{"warning", "success", `{"status":"skipped","warnings":["incomplete"],"summary":{"files_reviewed":0,"comments":0}}`, 1},
		{"budget", "success", `{"status":"skipped","summary":{"files_reviewed":0,"comments":0,"budget_exceeded":true}}`, 1},
		{"size limit", store.RunSkipped, "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := st.CreateReviewRun(ctx, store.ReviewRun{RepoID: repo, PRNumber: 123, Status: tc.status, HeadSHA: "abc", BaseRef: "main", TriggerKind: "label"})
			if err != nil {
				t.Fatal(err)
			}
			var result *ocr.Result
			var size *sizeLimitExceeded
			if tc.status == store.RunSkipped {
				size = &sizeLimitExceeded{limit: 100}
				size.Added = 101
			} else if err := json.Unmarshal([]byte(tc.raw), &result); err != nil {
				t.Fatal(err)
			}
			calls := 0
			http.DefaultTransport = notificationTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":0}`))}, nil
			})
			hooks := []store.FeishuHook{{URL: "https://open.feishu.cn/open-apis/bot/v2/hook/demo"}}
			if tc.want == 0 {
				hooks = append(hooks, store.FeishuHook{Route: &feishu.Route{AppID: "cli_demo", Enabled: true, OnSuccess: true, ByAuthor: true, Thread: true, ChatID: "oc_team"}})
			}
			for _, hook := range hooks {
				if err := st.SaveFeishu(ctx, repo, hook); err != nil {
					t.Fatal(err)
				}
				if err := e.notify(id, size, result); err != nil {
					t.Fatal(err)
				}
				if calls != tc.want {
					t.Fatalf("got %d requests, want %d", calls, tc.want)
				}
			}
		})
	}
}
