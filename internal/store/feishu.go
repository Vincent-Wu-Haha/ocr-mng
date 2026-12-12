package store

import (
	"context"
	"database/sql"
	"encoding/json"
)

type FeishuHook struct {
	URL    string
	Secret string
}

func (s *Store) Feishu(ctx context.Context, repoID int64) (FeishuHook, error) {
	var cfg FeishuHook
	var encrypted string
	err := s.db.QueryRowContext(ctx, "SELECT encrypted FROM feishu_hooks WHERE repo_id=?", repoID).Scan(&encrypted)
	if err == sql.ErrNoRows {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	raw, err := s.decryptPAT(encrypted)
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal([]byte(raw), &cfg)
	return cfg, err
}

func (s *Store) SaveFeishu(ctx context.Context, repoID int64, cfg FeishuHook) error {
	if cfg.URL == "" {
		_, err := s.db.ExecContext(ctx, "DELETE FROM feishu_hooks WHERE repo_id=?", repoID)
		return err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	encrypted, err := s.encryptPAT(string(raw))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO feishu_hooks(repo_id,encrypted) VALUES(?,?)
 ON CONFLICT(repo_id) DO UPDATE SET encrypted=excluded.encrypted`, repoID, encrypted)
	return err
}
