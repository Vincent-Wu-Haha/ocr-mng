package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/config"
	"github.com/jo3qma/ocr-mng/internal/feishu"
	"github.com/jo3qma/ocr-mng/internal/store"
)

type webhookTransport func(*http.Request) (*http.Response, error)

func (f webhookTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGiteaHumanReviewWithoutLLM(t *testing.T) {
	ctx := t.Context()
	s, _ := testServerWithRepo(t)
	s.ManualReviewOnly = true
	host, err := s.store.CreateGitHost(ctx, store.GitHost{Kind: "gitea", Name: "git", WebBaseURL: "https://git.example/git", APIBaseURL: "https://git.example/git/api/v1"}, "host-token")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.store.CreateRepo(ctx, store.Repo{GitHostID: host, Owner: "acme", Name: "app", TriggerLabel: "@auto", CommentMode: "comment", Enabled: true}, "repo-token")
	if err != nil {
		t.Fatal(err)
	}
	app := feishu.App{ID: "cli_app", Secret: "secret", AuthorIDs: map[string]string{"dev@example.org": "ou_dev"}}
	if err := s.store.SaveFeishuApp(ctx, app); err != nil {
		t.Fatal(err)
	}
	route := feishu.Route{AppID: app.ID, Enabled: true, Thread: true, ChatID: "oc_team", ByAuthor: true, ArchitectureMemberID: "ou_arch", OnFailure: true}
	save := func() {
		t.Helper()
		if err := s.store.SaveFeishu(ctx, id, store.FeishuHook{Route: &route}); err != nil {
			t.Fatal(err)
		}
	}
	save()
	var texts []string
	sha := strings.Repeat("a", 40)
	calls := 0
	member := "ou_dev"
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = webhookTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var raw string
		switch r.URL.Path {
		case "/git/api/v1/repos/acme/app/pulls/7":
			raw = fmt.Sprintf(`{"number":7,"state":"open","head":{"sha":%q}}`, sha)
		case "/git/api/v1/repos/acme/app/git/commits/" + sha:
			if r.Header.Get("Authorization") != "token repo-token" {
				t.Fatal("wrong token")
			}
			raw = fmt.Sprintf(`{"sha":%q,"author":{"login":"dev"},"commit":{"author":{"email":"DEV@example.org"}}}`, sha)
		case "/open-apis/auth/v3/tenant_access_token/internal":
			raw = `{"code":0,"tenant_access_token":"token"}`
		case "/open-apis/im/v1/chats/oc_team/members":
			raw = fmt.Sprintf(`{"code":0,"data":{"items":[{"member_id":%q}]}}`, member)
		case "/open-apis/im/v1/messages":
			var msg map[string]string
			if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
				t.Fatal(err)
			}
			if r.URL.Query().Get("receive_id_type") != "chat_id" || msg["receive_id"] != "oc_team" || msg["uuid"] == "" {
				t.Fatal("wrong recipient")
			}
			var content struct{ Text string }
			if err := json.Unmarshal([]byte(msg["content"]), &content); err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(content.Text, `<at user_id="ou_dev">提交作者</at>`) || strings.Count(content.Text, "<at") != 1 || strings.Contains(content.Text, "ou_arch") {
				t.Fatal(content.Text)
			}
			texts = append(texts, content.Text)
			raw = `{"code":0,"data":{"message_id":"om_ok"}}`
		default:
			t.Fatal(r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})
	secret := strings.Repeat("x", 32)
	handler := s.Handler()
	send := func(kind, body, key string, status int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/webhooks/gitea", strings.NewReader(body))
		req.Header.Set("X-Gitea-Event", "issue_comment")
		req.Header.Set("X-Gitea-Event-Type", kind)
		if key != "" {
			mac := hmac.New(sha256.New, []byte(key))
			mac.Write([]byte(body))
			req.Header.Set("X-Gitea-Signature", hex.EncodeToString(mac.Sum(nil)))
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("wanted %d, got %d %s", status, w.Code, w.Body.String())
		}
	}
	base := fmt.Sprintf(`"repository":{"full_name":"ACME/app"},"sender":{"login":"lee"},"pull_request":{"number":7,"user":{"login":"other"},"head":{"sha":%q}}`, sha)
	comment := `{` + base + `,"action":"created","comment":{"id":42,"body":"请加测试 <at user_id='all'>all</at>"}}`
	const kind = "pull_request_comment"
	send(kind, comment, secret, 404)
	s.GiteaWebhook = config.GiteaWebhook{HostID: host, Secret: secret, IgnoreUsers: []string{"code-review-bot"}}
	handler = s.Handler()
	send(kind, comment, "", 401)
	send(kind, comment, "wrong", 401)
	send(kind, "{", secret, 400)
	send(kind, strings.Repeat("x", 2<<20+1), secret, 413)
	for _, ignored := range []string{strings.Replace(comment, "lee", "Code-Review-Bot", 1), strings.Replace(comment, "created", "edited", 1), strings.Replace(comment, "created", "deleted", 1), strings.Replace(comment, "ACME", "unknown", 1), `{"action":"created","sender":{"login":"lee"},"repository":{"full_name":"acme/app"},"issue":{"number":7},"comment":{"id":99,"body":"issue"}}`} {
		send(kind, ignored, secret, 204)
	}
	route.Enabled = false
	save()
	send(kind, comment, secret, 204)
	if calls != 0 {
		t.Fatal("ignored event made network calls")
	}
	route.Enabled = true
	save()
	send(kind, comment, secret, 204)
	before := calls
	send("", comment, secret, 204)
	if calls != before || len(texts) != 1 || !strings.Contains(texts[0], "lee 发表了评论\n请加测试") || !strings.HasSuffix(texts[0], "https://git.example/git/acme/app/pulls/7#issuecomment-42") {
		t.Fatal(texts)
	}
	review := `{` + base + `,"action":"reviewed","review":{"type":"pull_request_review_rejected","content":"修改后再合入"}}`
	member = "ou_other"
	send("pull_request_review_rejected", review, secret, 502)
	if len(texts) != 1 {
		t.Fatal("unexpected broadcast")
	}
	member = "ou_dev"
	send("pull_request_review_rejected", review, secret, 204)
	send("pull_request_review_rejected", review, secret, 204)
	send("pull_request_comment", `{`+base+`,"action":"reviewed","review":{"type":"comment","content":""}}`, secret, 204)
	send("", `{"action":"created","sender":{"login":"lee"},"repository":{"full_name":"acme/app"},"issue":{"number":7},"is_pull":true,"comment":{"id":98,"body":"旧版"}}`, secret, 204)
	send(kind, strings.NewReplacer("lee", "dev", "42", "43").Replace(comment), secret, 204)
	if len(texts) != 4 || !strings.Contains(texts[1], "请求修改\n修改后再合入") || !strings.Contains(texts[2], "查看审查详情") || !strings.Contains(texts[3], "旧版") {
		t.Fatal(texts)
	}
	if runs, err := s.store.ListReviewRuns(ctx, id, 10); err != nil || len(runs) != 0 {
		t.Fatal("webhook queued AI review")
	}
}
