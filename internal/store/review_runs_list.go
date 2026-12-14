package store

import (
	"context"
	"strings"
	"time"
)

// ReviewRunListOpts filters the global review run list (repo_id = 0 means any repo).
type ReviewRunListOpts struct {
	RepoID int64
	Status string
	Since  *time.Time
}

func reviewRunListWhere(opts ReviewRunListOpts) (string, []any) {
	var parts []string
	var args []any
	if opts.RepoID > 0 {
		parts = append(parts, "rr.repo_id=?")
		args = append(args, opts.RepoID)
	}
	if st := strings.TrimSpace(opts.Status); st != "" {
		parts = append(parts, "rr.status=?")
		args = append(args, st)
	}
	if opts.Since != nil {
		parts = append(parts, "COALESCE(rr.finished_at, rr.created_at) >= ?")
		args = append(args, opts.Since.UTC().Format(time.RFC3339))
	}
	if len(parts) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(parts, " AND "), args
}

const reviewRunListSelect = `
	SELECT rr.id, rr.repo_id, rr.pr_number, rr.head_sha, rr.base_ref, rr.status,
        CASE WHEN rr.is_backfill THEN 'backfill' ELSE rr.trigger_kind END, rr.error_message,
		rr.comment_url, rr.ocr_output_path, rr.llm_provider_name, rr.llm_model_name, rr.started_at, rr.finished_at, rr.created_at,
		r.owner, r.name
	FROM review_runs rr
	LEFT JOIN repos r ON r.id = rr.repo_id`

const reviewRunListOrder = ` ORDER BY rr.created_at DESC, rr.id DESC `

// CountReviewRunsFiltered counts runs matching opts.
func (s *Store) CountReviewRunsFiltered(ctx context.Context, opts ReviewRunListOpts) (int, error) {
	where, args := reviewRunListWhere(opts)
	q := `SELECT COUNT(*) FROM review_runs rr` + where
	var n int
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

// ListReviewRunsFiltered returns a page of runs matching opts.
func (s *Store) ListReviewRunsFiltered(ctx context.Context, opts ReviewRunListOpts, limit, offset int) ([]ReviewRun, error) {
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	where, args := reviewRunListWhere(opts)
	q := reviewRunListSelect + where + reviewRunListOrder + ` LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanReviewRuns(rows)
}
