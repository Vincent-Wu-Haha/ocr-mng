package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const (
	InitialSkip     = "skip"
	InitialInclude  = "include"
	TriggerBackfill = "backfill"
)

// Revision identifies exactly the PR version shown at preview.
type Revision struct {
	RepoID     int64
	Number     int
	Head, Base string
}

type OpenPull struct {
	Revision
	Title                                       string
	Draft                                       bool
	UpdatedAt, ObservedAt                       time.Time
	Owner, Repo, Kind, WebBase, Success, Status string
	RunID                                       int64
	Eligible                                    bool
}

// SyncOpenPulls replaces a complete, successfully fetched listing. Initial
// suppression and initial backfills commit with it, even for an empty repo.
func (s *Store) SyncOpenPulls(ctx context.Context, repo Repo, pulls []OpenPull) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var include bool
	err = tx.QueryRowContext(ctx, `DELETE FROM initial_polls WHERE repo_id=? RETURNING include_existing`, repo.ID).Scan(&include)
	initial := err == nil && repo.TriggerLabel == AutoTrigger
	if err != nil && err != sql.ErrNoRows {
		return 0, err
	}
	var current bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM repos WHERE id=? AND enabled=1 AND git_host_id=? AND owner=? AND name=? AND trigger_label=?)`, repo.ID, repo.GitHostID, repo.Owner, repo.Name, repo.TriggerLabel).Scan(&current); err != nil {
		return 0, err
	}
	if !current {
		return 0, errors.New("repo changed while polling")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	queued := 0
	for _, p := range pulls {
		if p.Number <= 0 || p.Head == "" {
			return 0, errors.New("incomplete pull request in listing")
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO open_pulls(repo_id,pr_number,title,draft,head_sha,base_ref,updated_at,observed_at,skipped)
 VALUES (?,?,?,?,?,?,?,?,?)
 ON CONFLICT(repo_id,pr_number) DO UPDATE SET title=excluded.title,draft=excluded.draft,head_sha=excluded.head_sha,
 base_ref=excluded.base_ref,updated_at=excluded.updated_at,observed_at=excluded.observed_at,
 skipped=(open_pulls.skipped AND open_pulls.head_sha=excluded.head_sha)`,
			repo.ID, p.Number, p.Title, p.Draft, p.Head, p.Base, p.UpdatedAt.UTC().Format(time.RFC3339), now, initial && !include)
		if err != nil {
			return 0, err
		}
		if !initial {
			continue
		}
		if include {
			p.RepoID = repo.ID
			ok, err := enqueueBackfill(ctx, tx, p.Revision)
			if err != nil {
				return 0, err
			}
			if ok {
				queued++
			}
		} else if _, err = tx.ExecContext(ctx, `INSERT INTO auto_review_state(repo_id,pr_number,last_attempt) VALUES(?,?,?) ON CONFLICT DO NOTHING`, repo.ID, p.Number, p.Head); err != nil {
			return 0, err
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM open_pulls WHERE repo_id=? AND observed_at<>?`, repo.ID, now); err != nil {
		return 0, err
	}
	return queued, tx.Commit()
}

func (s *Store) ListOpenPulls(ctx context.Context) ([]OpenPull, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.repo_id,p.pr_number,p.head_sha,p.base_ref,p.title,p.draft,p.updated_at,p.observed_at,
 r.owner,r.name,h.kind,h.web_base_url,r.enabled,r.trigger_label,p.skipped,x.repo_id IS NOT NULL,
 coalesce(a.last_attempt,''),coalesce(nullif(a.last_success,''),prev.head_sha,''),coalesce(rr.id,0),coalesce(rr.head_sha,''),coalesce(rr.status,'')
 FROM open_pulls p JOIN repos r ON r.id=p.repo_id JOIN git_hosts h ON h.id=r.git_host_id
 LEFT JOIN review_exclusions x ON x.repo_id=p.repo_id AND x.pr_number=p.pr_number
 LEFT JOIN auto_review_state a ON a.repo_id=p.repo_id AND a.pr_number=p.pr_number
 LEFT JOIN review_runs rr ON rr.id=(SELECT max(id) FROM review_runs WHERE repo_id=p.repo_id AND pr_number=p.pr_number)
 LEFT JOIN review_runs prev ON prev.id=(SELECT max(id) FROM review_runs WHERE repo_id=p.repo_id AND pr_number=p.pr_number AND status='success')
 ORDER BY p.updated_at DESC,r.owner,r.name,p.pr_number DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []OpenPull
	for rows.Next() {
		var p OpenPull
		var enabled, skipped, excluded bool
		var label, attempt, head, status, updated, observed string
		if err := rows.Scan(&p.RepoID, &p.Number, &p.Head, &p.Base, &p.Title, &p.Draft, &updated, &observed, &p.Owner, &p.Repo, &p.Kind, &p.WebBase, &enabled, &label, &skipped, &excluded, &attempt, &p.Success, &p.RunID, &head, &status); err != nil {
			return nil, err
		}
		if p.UpdatedAt, err = time.Parse(time.RFC3339, updated); err != nil {
			return nil, err
		}
		if p.ObservedAt, err = time.Parse(time.RFC3339, observed); err != nil {
			return nil, err
		}
		active := status == "pending" || status == "running"
		ended := head == p.Head && (status == "failed" || status == RunSkipped || status == RunSuperseded)
		switch {
		case active && head != p.Head:
			p.Status = "superseded"
		case excluded && !active:
			p.Status = RunSkipped
		case active || ended:
			p.Status = status
		case p.Success == p.Head:
			p.Status = "success"
		case !enabled:
			p.Status = "disabled"
		case label != AutoTrigger:
			p.Status = "label"
		case skipped:
			p.Status = "skipped"
		case p.Success != "":
			p.Status = "stale"
		case attempt == p.Head:
			p.Status = "recorded"
		default:
			p.Status = "unreviewed"
		}
		p.Eligible = !excluded && enabled && label == AutoTrigger && !active && p.Success != p.Head && !ended
		out = append(out, p)
	}
	return out, rows.Err()
}

// A stale preview must never enqueue a different revision. Keep the existing
// manual/label CHECK for older databases and distinguish backfills on read.
func enqueueBackfill(ctx context.Context, tx *sql.Tx, p Revision) (bool, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO review_runs(repo_id,pr_number,head_sha,base_ref,status,trigger_kind,is_backfill,created_at)
 SELECT p.repo_id,p.pr_number,p.head_sha,p.base_ref,'pending','manual',1,?
 FROM open_pulls p JOIN repos r ON r.id=p.repo_id
 WHERE r.enabled=1 AND r.trigger_label=? AND p.repo_id=? AND p.pr_number=? AND p.head_sha=? AND p.base_ref=?
 AND NOT EXISTS (SELECT 1 FROM review_exclusions x WHERE x.repo_id=p.repo_id AND x.pr_number=p.pr_number)
 AND NOT EXISTS (SELECT 1 FROM review_runs u WHERE u.repo_id=p.repo_id AND u.pr_number=p.pr_number AND
 (u.status IN ('pending','running') OR u.head_sha=p.head_sha))
 AND NOT EXISTS (SELECT 1 FROM auto_review_state a WHERE a.repo_id=p.repo_id AND a.pr_number=p.pr_number AND a.last_success=p.head_sha)`,
		time.Now().UTC().Format(time.RFC3339), AutoTrigger, p.RepoID, p.Number, p.Head, p.Base)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO auto_review_state(repo_id,pr_number,last_attempt) VALUES(?,?,?)
 ON CONFLICT(repo_id,pr_number) DO UPDATE SET last_attempt=excluded.last_attempt`, p.RepoID, p.Number, p.Head)
	return err == nil, err
}

var ErrPullChanged = errors.New("selection changed, refresh open pull requests")

func (s *Store) QueueBackfills(ctx context.Context, items []Revision) error {
	if len(items) == 0 {
		return ErrPullChanged
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, item := range items {
		ok, err := enqueueBackfill(ctx, tx, item)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("PR #%d: %w", item.Number, ErrPullChanged)
		}
	}
	return tx.Commit()
}
