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
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/config"
	"github.com/jo3qma/ocr-mng/internal/feishu"
	"github.com/jo3qma/ocr-mng/internal/store"
)

func TestReviewerForm(t *testing.T) {
	s, id := testServerWithRepo(t)
	ctx := t.Context()
	app := feishu.App{ID: "cli_test", Secret: "secret"}
	if err := s.store.SaveFeishuApp(ctx, app); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	form := url.Values{"app_id": {app.ID}, "repo": {strconv.FormatInt(id, 10)}, "chat": {"oc_test"}, "by_author": {"on"}, "enabled": {"on"}, "message": {"hello"}, "success": {"on"}, "reviewer": {"ou_a"}, "second_reviewer": {"ou_b"}, "architecture_member": {"ou_other"}}
	save := func(status int, wantA, wantB string) {
		t.Helper()
		req := httptest.NewRequest("POST", "/feishu/route", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth("admin", "admin")
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatal(res.Code, res.Body.String())
		}
		hook, err := s.store.Feishu(ctx, id)
		if err != nil || hook.Route == nil || hook.Route.ReviewerID != wantA || hook.Route.SecondReviewerID != wantB || !hook.Route.ByAuthor {
			t.Fatal("wrong settings", err)
		}
	}
	save(303, "ou_a", "ou_b")
	req := httptest.NewRequest("GET", "/feishu", nil)
	req.SetBasicAuth("admin", "admin")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	for _, token := range []string{"仓库负责人一", "仓库负责人二", `name="reviewer" value="ou_a"`, `name="second_reviewer" value="ou_b"`, `name="architecture_member" value="ou_other"`} {
		if !strings.Contains(res.Body.String(), token) {
			t.Fatal("missing", token)
		}
	}
	form.Set("second_reviewer", "ou_a")
	save(400, "ou_a", "ou_b")
	form.Set("previous_second_reviewer", "ou_stale")
	form.Set("second_reviewer", "")
	save(409, "ou_a", "ou_b")
	form.Set("previous_second_reviewer", "ou_b")
	save(303, "ou_a", "")
	form.Del("previous_second_reviewer")
	form.Del("reviewer")
	form.Del("second_reviewer")
	save(303, "ou_a", "")
	form.Set("chat", "oc_next")
	form.Del("architecture_member")
	save(303, "", "")
}

func TestGiteaPrivateReviewRequests(t *testing.T) {
	ctx := t.Context()
	s, _ := testServerWithRepo(t)
	s.ManualReviewOnly = true
	host, err := s.store.CreateGitHost(ctx, store.GitHost{Kind: "gitea", Name: "git", WebBaseURL: "https://git.example/git", APIBaseURL: "https://git.example/git/api/v1"}, "token")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.store.CreateRepo(ctx, store.Repo{GitHostID: host, Owner: "acme", Name: "app", TriggerLabel: "@auto", CommentMode: "comment", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	app := feishu.App{ID: "cli_test", Secret: "secret", AuthorIDs: map[string]string{"a@example.org": "ou_a", "b@example.org": "ou_b", "c@example.org": "ou_c"}}
	if err := s.store.SaveFeishuApp(ctx, app); err != nil {
		t.Fatal(err)
	}
	route := feishu.Route{AppID: app.ID, Enabled: true, ByAuthor: true, ChatID: "oc_team", ArchitectureMemberID: "ou_arch"}
	save := func() {
		t.Helper()
		if err := s.store.SaveFeishu(ctx, id, store.FeishuHook{Route: &route}); err != nil {
			t.Fatal(err)
		}
	}
	save()
	s.GiteaWebhook = config.GiteaWebhook{HostID: host, Secret: strings.Repeat("s", 32)}
	h := s.Handler()
	var dms []string
	author, head, state := "a", strings.Repeat("a", 40), "open"
	calls := 0
	failB := false
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = webhookTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var raw string
		switch r.URL.Path {
		case "/git/api/v1/repos/acme/app/pulls/7":
			raw = fmt.Sprintf(`{"number":7,"state":%q,"head":{"sha":%q},"title":"WIP: hello <at>","draft":true}`, state, head)
		case "/git/api/v1/repos/acme/app/git/commits/" + head:
			raw = fmt.Sprintf(`{"sha":%q,"author":{"login":%q},"commit":{"author":{"email":"%s@example.org"}}}`, head, author, author)
		case "/open-apis/auth/v3/tenant_access_token/internal":
			raw = `{"code":0,"tenant_access_token":"token"}`
		case "/open-apis/im/v1/chats/oc_team/members":
			raw = `{"code":0,"data":{"items":[{"member_id":"ou_a"},{"member_id":"ou_b"}]}}`
		case "/open-apis/im/v1/messages":
			var msg map[string]string
			if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
				t.Fatal(err)
			}
			var c struct{ Text string }
			if err := json.Unmarshal([]byte(msg["content"]), &c); err != nil {
				t.Fatal(err)
			}
			if r.URL.Query().Get("receive_id_type") != "open_id" || !strings.Contains(c.Text, "WIP: hello") || strings.Contains(c.Text, "<at") || !strings.Contains(c.Text, head[:10]) || !strings.HasSuffix(c.Text, "https://git.example/git/acme/app/pulls/7") {
				t.Fatal("invalid private request", c.Text)
			}
			dms = append(dms, msg["receive_id"])
			raw = `{"code":0,"data":{"message_id":"om_ok"}}`
			if failB && msg["receive_id"] == "ou_b" {
				raw = `{"code":1000}`
			}
		default:
			t.Fatal(r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})
	post := func(kind, action, after, want string, status int) {
		t.Helper()
		dms = nil
		raw := fmt.Sprintf(`{"action":%q,"sender":{"login":"pusher"},"repository":{"full_name":"acme/app"},"pull_request":{"number":7,"state":"open","draft":true,"head":{"sha":%q}},"after":%q}`, action, head, after)
		req := httptest.NewRequest("POST", "/webhooks/gitea", strings.NewReader(raw))
		req.Header.Set("X-Gitea-Event-Type", kind)
		mac := hmac.New(sha256.New, []byte(s.GiteaWebhook.Secret))
		mac.Write([]byte(raw))
		req.Header.Set("X-Gitea-Signature", hex.EncodeToString(mac.Sum(nil)))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status || strings.Join(dms, ",") != want {
			t.Fatalf("status %d recipients %v", w.Code, dms)
		}
	}
	post("pull_request", "opened", "", "", 204)
	route.ReviewerID, route.SecondReviewerID = "ou_a", "ou_b"
	save()
	for _, a := range []string{"closed", "edited", "reopened", "assigned"} {
		post("pull_request", a, "", "", 204)
	}
	post("push", "opened", "", "", 204)
	post("pull_request_sync", "synchronized", strings.Repeat("0", 40), "", 204)
	if calls != 0 {
		t.Fatal("unexpected API call")
	}
	post("pull_request", "opened", "", "ou_b", 204)
	post("pull_request_sync", "synchronized", head, "", 204)
	author, head = "b", strings.Repeat("b", 40)
	post("pull_request_sync", "synchronized", head, "ou_a", 204)
	author, head = "c", strings.Repeat("c", 40)
	post("pull_request_sync", "synchronized", strings.Repeat("e", 40), "", 204)
	failB = true
	post("pull_request_sync", "synchronized", head, "ou_a,ou_b", 502)
	failB = false
	post("pull_request_sync", "synchronized", head, "ou_b", 204)
	post("pull_request_sync", "synchronized", head, "", 204)
	route.ByAuthor, route.SecondReviewerID = false, ""
	save()
	head = strings.Repeat("d", 40)
	post("pull_request", "synchronized", head, "ou_a", 204)
	state, head = "closed", strings.Repeat("f", 40)
	post("pull_request", "opened", "", "", 204)
	if runs, err := s.store.ListReviewRuns(ctx, id, 10); err != nil || len(runs) != 0 {
		t.Fatal("scheduled an AI run")
	}
}
