package store

import (
	"database/sql"
	"sync"
	"sync/atomic"
	"testing"
)

func TestWebhookClaimConcurrent(t *testing.T) {
	st, repo := pullFixture(t)
	id := repo("app", InitialSkip).ID
	ctx := t.Context()
	var winners atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if won, err := st.ClaimWebhook(ctx, id, "comment:1"); err != nil {
				t.Error(err)
			} else if won {
				winners.Add(1)
			}
		})
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatalf("got %d concurrent claims", winners.Load())
	}
}

func TestWebhookDeliveryLifecycle(t *testing.T) {
	ctx := t.Context()
	path := t.TempDir() + "/db"
	open := func() *Store {
		st, err := Open(path, make([]byte, 32))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}
	st := open()
	host, err := st.CreateGitHost(ctx, GitHost{Name: "test", Kind: "gitea"}, "")
	if err != nil {
		t.Fatal(err)
	}
	repo := func(name string) int64 {
		id, err := st.CreateRepo(ctx, Repo{GitHostID: host, Owner: "org", Name: name, CommentMode: "comment"}, "")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	id, other := repo("app"), repo("lib")
	claim := func(repoID int64, key string, want bool) {
		t.Helper()
		if got, err := st.ClaimWebhook(ctx, repoID, key); err != nil || got != want {
			t.Fatalf("claim %d %s: got %v, err %v", repoID, key, got, err)
		}
	}
	claim(id, "a", true)
	if err := st.FinishWebhook(ctx, id, "a", false); err != nil {
		t.Fatal(err)
	}
	claim(id, "a", true)
	if err := st.FinishWebhook(ctx, id, "a", true); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishWebhook(ctx, id, "a", false); err != sql.ErrNoRows {
		t.Fatalf("released completed claim: %v", err)
	}
	claim(id, "b", true)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st = open()
	claim(id, "a", false)
	claim(other, "a", true)
	claim(id, "b", false)
	if _, err := st.db.ExecContext(ctx, "UPDATE webhook_deliveries SET lease_until=0 WHERE event_key='b'"); err != nil {
		t.Fatal(err)
	}
	claim(id, "b", true)
	if _, _, _, err := st.DeleteRegisteredRepo(ctx, id); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := st.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM webhook_deliveries").Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected only the other repository's row, got %d: %v", count, err)
	}
}
