package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

const AutoTrigger = "@auto"

type AutoState struct {
	Head, Base string
	Published  []string
}

func (s *Store) AutoState(ctx context.Context, repo int64, pr int) (AutoState, error) {
	var v AutoState
	var raw string
	err := s.db.QueryRowContext(ctx, "SELECT last_success,base_ref,published FROM auto_review_state WHERE repo_id=? AND pr_number=?", repo, pr).Scan(&v.Head, &v.Base, &raw)
	if err == sql.ErrNoRows {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	err = json.Unmarshal([]byte(raw), &v.Published)
	return v, err
}

func (s *Store) SaveAutoSuccess(ctx context.Context, run ReviewRun, published []string) error {
	raw, err := json.Marshal(published)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO auto_review_state(repo_id,pr_number,last_attempt,last_success,base_ref,published)
 VALUES (?,?,?,?,?,?) ON CONFLICT(repo_id,pr_number) DO UPDATE SET
 last_attempt=excluded.last_attempt,last_success=excluded.last_success,base_ref=excluded.base_ref,published=excluded.published`,
		run.RepoID, run.PRNumber, run.HeadSHA, run.HeadSHA, run.BaseRef, string(raw))
	return err
}

// The upstream queue names scheduled runs "label" and interactive runs "manual".
// Record the revision in the same transaction as the job, only when it was queued.
func (s *Store) QueueRevision(ctx context.Context, repo int64, pr int, head, base string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `INSERT INTO review_runs(repo_id,pr_number,head_sha,base_ref,status,trigger_kind,created_at)
 SELECT ?,?,?,?,'pending','label',?
 WHERE EXISTS (SELECT 1 FROM repos WHERE id=? AND enabled=1 AND trigger_label=?)
 AND NOT EXISTS (SELECT 1 FROM review_exclusions WHERE repo_id=? AND pr_number=?)
 AND NOT EXISTS (SELECT 1 FROM review_runs WHERE repo_id=? AND pr_number=? AND status IN ('pending','running'))
 AND NOT EXISTS (SELECT 1 FROM auto_review_state WHERE repo_id=? AND pr_number=? AND last_attempt=?)`,
		repo, pr, head, base, time.Now().UTC().Format(time.RFC3339), repo, AutoTrigger, repo, pr, repo, pr, repo, pr, head)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO auto_review_state(repo_id,pr_number,last_attempt) VALUES (?,?,?)
 ON CONFLICT(repo_id,pr_number) DO UPDATE SET last_attempt=excluded.last_attempt`, repo, pr, head)
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) HasToken(ctx context.Context, repoID int64) (bool, error) {
	var ready bool
	err := s.db.QueryRowContext(ctx, `SELECT coalesce(r.repo_pat_encrypted,'')<>'' OR coalesce(h.host_pat_encrypted,'')<>''
 FROM repos r JOIN git_hosts h ON h.id=r.git_host_id WHERE r.id=?`, repoID).Scan(&ready)
	return ready, err
}
