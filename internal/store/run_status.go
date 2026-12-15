package store

import (
	"context"
	"strings"
)

// SQLite requires rebuilding the table to extend its status CHECK. Legacy
// installations appended is_backfill last, so copy by name, never by position.
func (s *Store) migrateRunStatuses(ctx context.Context) error {
	var ddl string
	if err := s.db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='table' AND name='review_runs'`).Scan(&ddl); err != nil {
		return err
	}
	if strings.Contains(ddl, "'superseded'") {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	const columns = `id, repo_id, pr_number, head_sha, base_ref, status, trigger_kind, is_backfill,
		error_message, comment_url, ocr_output_path, llm_provider_name, llm_model_name, started_at, finished_at, created_at`
	// Keep the high-water mark even when retention deleted the newest rows.
	for _, stmt := range []string{
		`ALTER TABLE review_runs RENAME TO review_runs_old`,
		`DROP INDEX IF EXISTS idx_review_runs_repo`,
		`DROP INDEX IF EXISTS idx_review_runs_status`,
		`DROP INDEX IF EXISTS idx_review_runs_pull`,
		schemaSQL,
		`INSERT INTO review_runs (` + columns + `) SELECT ` + columns + ` FROM review_runs_old`,
		`UPDATE sqlite_sequence SET seq = max(seq, coalesce((SELECT seq FROM sqlite_sequence WHERE name='review_runs_old'),0)) WHERE name='review_runs'`,
		`DROP TABLE review_runs_old`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return tx.Commit()
}
