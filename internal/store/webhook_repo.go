package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// A webhook is scoped to one configured host. Reject ambiguous aliases instead
// of choosing between two different notification routes for the same repo.
func (s *Store) WebhookRepoID(ctx context.Context, hostID int64, fullName string) (int64, error) {
	owner, name, ok := strings.Cut(fullName, "/")
	if !ok || name == "" || owner == "" || strings.Contains(name, "/") {
		return 0, nil
	}
	var id sql.NullInt64
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT MIN(id), COUNT(*) FROM repos WHERE git_host_id=? AND owner=? COLLATE NOCASE AND name=? COLLATE NOCASE`, hostID, owner, name).Scan(&id, &count)
	if err != nil {
		return 0, err
	}
	if count > 1 {
		return 0, errors.New("ambiguous repository")
	}
	if !id.Valid {
		return 0, nil
	}
	return id.Int64, nil
}
