package store

import (
	"context"
	"strings"
	"testing"
)

func TestAutoQueuePersistence(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir() + "/db"
	key := []byte(strings.Repeat("x", 32))
	db, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	h, err := db.CreateGitHost(ctx, GitHost{Name: "test", Kind: "gitea", APIBaseURL: "https://example.org/api/v1", WebBaseURL: "https://example.org"}, "")
	if err != nil {
		t.Fatal(err)
	}
	r := Repo{GitHostID: h, Owner: "org", Name: "test", DefaultBranch: "main", TriggerLabel: AutoTrigger, CommentMode: "comment", Enabled: true}
	id, err := db.CreateRepo(ctx, r, "test")
	if err != nil {
		t.Fatal(err)
	}
	queue := func(head string, want bool) {
		t.Helper()
		got, err := db.QueueRevision(ctx, id, 42, head, "main")
		if err != nil || got != want {
			t.Fatalf("queue %s: %v, %v", head, got, err)
		}
	}
	queue("aaa", true)
	queue("aaa", false)
	queue("bbb", false)
	run, ok, err := db.ClaimNextPendingReviewRun(ctx)
	if !ok || err != nil {
		t.Fatal(err)
	}
	if err = db.SaveAutoSuccess(ctx, run, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	run.Status = "success"
	if err = db.UpdateReviewRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	queue("aaa", false)
	queue("bbb", true)
	run, ok, err = db.ClaimNextPendingReviewRun(ctx)
	if !ok || err != nil {
		t.Fatal(err)
	}
	run.Status = "failed"
	if err = db.UpdateReviewRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	queue("bbb", false)
	s, err := db.AutoState(ctx, id, 42)
	if err != nil || s.Head != "aaa" || s.Base != "main" || len(s.Published) != 1 {
		t.Fatalf("%+v %v", s, err)
	}
	r.ID = id
	r.Enabled = false
	if err = db.UpdateRepo(ctx, r, "", false); err != nil {
		t.Fatal(err)
	}
	queue("ccc", false)
	hook := FeishuHook{URL: "https://open.feishu.cn/open-apis/bot/v2/hook/example", Secret: "test-secret"}
	if err = db.SaveFeishu(ctx, id, hook); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err = db.db.QueryRow("SELECT encrypted FROM feishu_hooks").Scan(&raw); err != nil || strings.Contains(raw, hook.Secret) || strings.Contains(raw, hook.URL) {
		t.Fatal("hook storage")
	}
	got, err := db.Feishu(ctx, id)
	if err != nil || got != hook {
		t.Fatal("hook round trip")
	}
	if err = db.SaveFeishu(ctx, id, FeishuHook{}); err != nil {
		t.Fatal(err)
	}
	got, err = db.Feishu(ctx, id)
	if err != nil || got.URL != "" {
		t.Fatal("hook removal")
	}
}
