package review

import (
	"encoding/json"
	"fmt"
	"github.com/jo3qma/ocr-mng/internal/feishu"
	"github.com/jo3qma/ocr-mng/internal/store"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestAuthorNotification(t *testing.T) {
	st, err := store.Open(t.TempDir()+"/review.db", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := t.Context()
	host, err := st.CreateGitHost(ctx, store.GitHost{Name: "git", Kind: "gitea", APIBaseURL: "https://git.example.com/git/api/v1", WebBaseURL: "https://git.example.com/git"}, "pat")
	if err != nil {
		t.Fatal(err)
	}
	repo, err := st.CreateRepo(ctx, store.Repo{GitHostID: host, Owner: "team", Name: "app", DefaultBranch: "main", TriggerLabel: "@auto", CommentMode: "comment"}, "")
	if err != nil {
		t.Fatal(err)
	}
	app := feishu.App{ID: "cli_app", Secret: "demo", AuthorIDs: map[string]string{"alias@example.com": "ou_author"}}
	if err = st.SaveFeishuApp(ctx, app); err != nil {
		t.Fatal(err)
	}
	r := feishu.Route{AppID: app.ID, Enabled: true, Thread: true, ByAuthor: true, OnSuccess: true, OnFailure: true, ChatID: "oc_team", Message: feishu.DefaultMessage, Reply: feishu.DefaultReply}
	if err = st.SaveFeishu(ctx, repo, store.FeishuHook{Route: &r}); err != nil {
		t.Fatal(err)
	}
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	sha := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name, email, member, status, raw, expect string
		mention                                  bool
	}{
		{"mapped", "ALIAS@example.com", "ou_author", "success", `{"status":"complete","comments":[{},{}]}`, "2 个问题", true},
		{"directory", "api@example.com", "ou_api", "success", `{"status":"complete","summary":{"files_reviewed":1,"comments":0}}`, "可以合入代码", true},
		{"unknown", "other@example.com", "ou_author", "success", `{"status":"complete","summary":{"files_reviewed":0,"comments":0}}`, "人工核对", false},
		{"left", "alias@example.com", "ou_other", "failed", `{"warnings":["context deadline exceeded private@example.com"]}`, "请求超时", false},
		{"partial", "alias@example.com", "ou_author", "success", `{"status":"completed_with_errors","summary":{"files_reviewed":1,"comments":0}}`, "人工核对", true},
		{"budget", "alias@example.com", "ou_author", "success", `{"status":"complete","summary":{"files_reviewed":1,"comments":0,"budget_exceeded":true}}`, "人工核对", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := t.TempDir() + "/out.json"
			if err := os.WriteFile(path, []byte(tc.raw), 0600); err != nil {
				t.Fatal(err)
			}
			id, err := st.CreateReviewRun(ctx, store.ReviewRun{RepoID: repo, PRNumber: 83, Status: tc.status, HeadSHA: sha, BaseRef: "main", TriggerKind: "manual"})
			if err != nil {
				t.Fatal(err)
			}
			run, err := st.GetReviewRun(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			run.OCROutputPath = path
			if tc.status == "failed" {
				run.ErrorMessage = "incomplete automatic review"
			}
			if err := st.UpdateReviewRun(ctx, run); err != nil {
				t.Fatal(err)
			}
			sent := 0
			http.DefaultTransport = notificationTransport(func(req *http.Request) (*http.Response, error) {
				raw := `{"code":0}`
				switch req.URL.Path {
				case "/git/api/v1/repos/team/app/git/commits/" + sha:
					if req.Header.Get("Authorization") != "token pat" {
						t.Fatal("no repo credential")
					}
					raw = fmt.Sprintf(`{"sha":%q,"commit":{"author":{"email":%q},"committer":{"email":"wrong@example.com"}}}`, sha, tc.email)
				case "/open-apis/auth/v3/tenant_access_token/internal":
					raw = `{"code":0,"tenant_access_token":"token"}`
				case "/open-apis/contact/v3/users/batch_get_id":
					switch tc.name {
					case "unknown":
						raw = `{"code":99991672}`
					case "directory":
						raw = `{"code":0,"data":{"user_list":[{"user_id":"ou_api","email":"api@example.com"}]}}`
					default:
						t.Fatal("unexpected directory request")
					}
				case "/open-apis/im/v1/chats/oc_team/members":
					raw = fmt.Sprintf(`{"code":0,"data":{"items":[{"member_id":%q}]}}`, tc.member)
				case "/open-apis/im/v1/messages", "/open-apis/im/v1/messages/om_root/reply":
					sent++
					var m struct{ Content string }
					if err := json.NewDecoder(req.Body).Decode(&m); err != nil {
						t.Fatal(err)
					}
					var msg struct{ Text string }
					if err := json.Unmarshal([]byte(m.Content), &msg); err != nil {
						t.Fatal(err)
					}
					if !strings.Contains(msg.Text, tc.expect) || strings.Contains(msg.Text, "@example") || strings.Contains(msg.Text, "可以合入代码") != (tc.name == "directory") {
						t.Fatal(msg.Text)
					}
					if strings.Contains(msg.Text, "<at ") != (sent == 2) || sent == 2 && !strings.Contains(msg.Text, tc.member) {
						t.Fatal("wrong mention", msg.Text)
					}
					raw = `{"code":0,"data":{"message_id":"om_root"}}`
				default:
					t.Fatal(req.URL.Path)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
			})
			err = (&Engine{store: st}).notify(id, nil)
			if tc.mention && (sent != 2 || err != nil) || !tc.mention && (sent != 1 || err == nil) {
				t.Fatalf("sent=%d err=%v", sent, err)
			}
		})
	}
}
