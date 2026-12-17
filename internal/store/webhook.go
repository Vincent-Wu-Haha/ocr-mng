package store

import (
	"context"
	"database/sql"
)

// ClaimWebhook atomically reserves an event for one minute. Delivery and
// finalization must finish within that lease. A crashed worker can be retried
// on redelivery, while a completed event (NULL lease) never expires.
func (s *Store) ClaimWebhook(ctx context.Context, repoID int64, key string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO webhook_deliveries(repo_id, event_key, lease_until)
		VALUES (?, ?, unixepoch('subsec') + 60)
		ON CONFLICT(repo_id, event_key) DO UPDATE SET lease_until=excluded.lease_until
		WHERE lease_until <= unixepoch('subsec')`, repoID, key)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// FinishWebhook records success or releases a failed attempt for immediate retry.
func (s *Store) FinishWebhook(ctx context.Context, repoID int64, key string, sent bool) error {
	query := "DELETE FROM webhook_deliveries"
	if sent {
		query = "UPDATE webhook_deliveries SET lease_until=NULL"
	}
	res, err := s.db.ExecContext(ctx, query+" WHERE repo_id=? AND event_key=? AND lease_until > unixepoch('subsec')", repoID, key)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
