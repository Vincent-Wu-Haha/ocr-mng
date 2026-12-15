package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/jo3qma/ocr-mng/internal/feishu"
)

type FeishuHook struct {
	URL    string
	Secret string
	Route  *feishu.Route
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
	return s.decodeFeishu(encrypted)
}

// ListFeishu reads all saved bindings in one query for the repository settings page.
func (s *Store) ListFeishu(ctx context.Context) (map[int64]FeishuHook, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT repo_id,encrypted FROM feishu_hooks")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	hooks := make(map[int64]FeishuHook)
	for rows.Next() {
		var id int64
		var encrypted string
		if err := rows.Scan(&id, &encrypted); err != nil {
			return nil, err
		}
		cfg, err := s.decodeFeishu(encrypted)
		if err != nil {
			return nil, err
		}
		hooks[id] = cfg
	}
	return hooks, rows.Err()
}

func (s *Store) decodeFeishu(encrypted string) (FeishuHook, error) {
	var cfg FeishuHook
	raw, err := s.decryptPAT(encrypted)
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal([]byte(raw), &cfg)
	return cfg, err
}

func (s *Store) SaveFeishu(ctx context.Context, repoID int64, cfg FeishuHook) error {
	if cfg.URL == "" && cfg.Route == nil {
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

func (s *Store) FeishuApp(ctx context.Context) (feishu.App, error) {
	var app feishu.App
	var enc string
	err := s.db.QueryRowContext(ctx, "SELECT encrypted FROM feishu_app WHERE id=1").Scan(&enc)
	if err == sql.ErrNoRows {
		return app, nil
	}
	if err != nil {
		return app, err
	}
	raw, err := s.decryptPAT(enc)
	if err != nil {
		return app, err
	}
	err = json.Unmarshal([]byte(raw), &app)
	return app, err
}

func (s *Store) SaveFeishuApp(ctx context.Context, app feishu.App) error {
	raw, err := json.Marshal(app)
	if err != nil {
		return err
	}
	enc, err := s.encryptPAT(string(raw))
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO feishu_app(id,encrypted) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET encrypted=excluded.encrypted", enc)
	return err
}
