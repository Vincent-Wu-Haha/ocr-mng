package review

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jo3qma/ocr-mng/internal/config"
	"github.com/jo3qma/ocr-mng/internal/feishu"
	"github.com/jo3qma/ocr-mng/internal/store"
)

// Exercise a real mirror and worktree without a network clone or a live model.
func TestReviewSizeLimit(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	git("config", "--global", "url."+dir+".insteadOf", "https://git.invalid/team/app.git")
	git("init", "-b", "main")
	git("config", "user.email", "test@example.org")
	git("config", "user.name", "Test")
	write("file.txt", "old\n")
	git("add", ".")
	git("commit", "-m", "base")
	git("switch", "-c", "feature")
	write("file.txt", strings.Repeat("new\n", 4999))
	write("bin.dat", "\x00\x01")
	git("add", ".")
	git("commit", "-m", "exactly at limit")
	boundary := git("rev-parse", "HEAD")
	write("odd\tname\n.txt", "extra\n")
	git("add", ".")
	git("commit", "-m", "one over")
	head := git("rev-parse", "HEAD")
	git("switch", "main")
	write("unrelated.txt", "not part of PR\n")
	git("add", ".")
	git("commit", "-m", "base advanced")
	var liveHead atomic.Value
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/repos/team/app/pulls/7" {
			t.Errorf("unexpected PR operation %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintf(w, `{"state":"open","number":7,"head":{"sha":"%s"},"base":{"ref":"main"}}`, liveHead.Load())
	}))
	defer api.Close()
	st, err := store.Open(t.TempDir()+"/db", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	host, err := st.CreateGitHost(ctx, store.GitHost{Name: "fixture", Kind: "gitea", APIBaseURL: api.URL, WebBaseURL: "https://git.invalid"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	id, err := st.CreateRepo(ctx, store.Repo{GitHostID: host, Owner: "team", Name: "app", DefaultBranch: "main", TriggerLabel: store.AutoTrigger, CommentMode: "comment", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	app := feishu.App{ID: "cli_demo", Secret: "test"}
	if err := st.SaveFeishuApp(ctx, app); err != nil {
		t.Fatal(err)
	}
	route := feishu.Route{AppID: app.ID, Enabled: true, ChatID: "oc_demo", OnSuccess: true, OnFailure: true, Thread: true, Message: "{repo} #{pr} {link}", Reply: "{result}"}
	if err := st.SaveFeishu(ctx, id, store.FeishuHook{Route: &route}); err != nil {
		t.Fatal(err)
	}
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	var messages []string
	http.DefaultTransport = notificationTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "open.feishu.cn" {
			return old.RoundTrip(req)
		}
		raw := `{"code":0,"tenant_access_token":"test"}`
		if strings.HasSuffix(req.URL.Path, "/messages") {
			var msg struct{ Content string }
			if err := json.NewDecoder(req.Body).Decode(&msg); err != nil {
				t.Fatal(err)
			}
			messages = append(messages, msg.Content)
			raw = `{"code":0,"data":{"message_id":"om_test"}}`
		} else if !strings.HasSuffix(req.URL.Path, "/tenant_access_token/internal") {
			t.Errorf("unexpected Feishu call %s", req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})
	e := NewEngine(config.Config{DataDir: t.TempDir(), OCRBinary: "nonexistent-test-ocr"}, st, nil)
	run := func(sha string) store.ReviewRun {
		t.Helper()
		liveHead.Store(sha)
		if ok, err := st.QueueRevision(ctx, id, 7, sha, "main"); err != nil || !ok {
			t.Fatal(ok, err)
		}
		pending, ok, err := st.ClaimNextPendingReviewRun(ctx)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		e.running.Store(1)
		e.runReview(pending)
		got, err := st.GetReviewRun(ctx, pending.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := run(head)
	if got.Status != store.RunSkipped || got.OCROutputPath != "" || got.LLMModelName != "" || got.CommentURL != "" || got.FinishedAt == nil || !strings.Contains(got.ErrorMessage, "5001") {
		t.Fatalf("oversize run %+v", got)
	}
	if len(messages) != 1 {
		t.Fatal(messages)
	}
	for _, want := range []string{"team/app", "/pulls/7", "5001", "5000", "删除 1", "跳过"} {
		if !strings.Contains(messages[0], want) {
			t.Fatalf("missing %s in %s", want, messages[0])
		}
	}
	if ok, err := st.QueueRevision(ctx, id, 7, head, "main"); err != nil || ok {
		t.Fatal("requeued", ok, err)
	}
	if state, err := st.AutoState(ctx, id, 7); err != nil || state.Head != "" {
		t.Fatal("advanced base", state, err)
	}
	if err := st.SaveFeishu(ctx, id, store.FeishuHook{}); err != nil {
		t.Fatal(err)
	}
	// No model is configured. Reaching model selection proves that equality passes.
	if got := run(boundary); got.Status != "failed" || !strings.HasPrefix(got.ErrorMessage, "llm:") {
		t.Fatalf("boundary %+v", got)
	}

	// The previous success reduces a 5,001-line PR to one new line.
	if err := st.SaveAutoSuccess(ctx, store.ReviewRun{RepoID: id, PRNumber: 7, HeadSHA: boundary, BaseRef: "main"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := run(head); got.Status != "failed" || !strings.HasPrefix(got.ErrorMessage, "llm:") {
		t.Fatalf("incremental %+v", got)
	}
}
