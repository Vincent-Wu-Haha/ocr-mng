package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jo3qma/ocr-mng/internal/crypto"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

type Store struct {
	db  *sql.DB
	key []byte
}

type GitHost struct {
	ID         int64
	Name       string
	Kind       string
	APIBaseURL string
	WebBaseURL string
	HasHostPAT bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

type Repo struct {
	InitialPoll            string // create only, applies to @auto repositories
	ID                     int64
	GitHostID              int64
	Owner                  string
	Name                   string
	DefaultBranch          string
	TriggerLabel           string
	PollIntervalSeconds    *int
	CommentMode            string
	RemoveLabelAfterReview bool
	ApproveOnZeroFindings  bool
	OCRRule                string
	OCRRequirement         string
	OCRBackgroundFile      string // repo-root-relative; empty = unset
	ReviewLanguage         string
	LLMRotation            []LLMPair // empty = follow Global; replaces Global entirely when non-empty
	Enabled                bool
	LastPolledAt           *time.Time
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

type RepoView struct {
	Repo
	HostName string
	HostKind string
}

type PRSnapshot struct {
	ID              int64
	RepoID          int64
	PRNumber        int
	HasTriggerLabel bool
	UpdatedAt       time.Time
}

const (
	RunSkipped    = "skipped"
	RunSuperseded = "superseded"
)

type ReviewRun struct {
	ID              int64
	RepoID          int64
	RepoOwner       string // live join from repos; empty if missing
	RepoName        string // live join from repos; empty if missing
	PRNumber        int
	HeadSHA         string
	BaseRef         string
	Status          string
	TriggerKind     string
	ErrorMessage    string
	CommentURL      string
	OCROutputPath   string
	LLMProviderName string // snapshot at execution
	LLMModelName    string // snapshot at execution
	StartedAt       *time.Time
	FinishedAt      *time.Time
	CreatedAt       time.Time
}

// RepoDisplay is Owner/Name for UI, or RepoID when the Registered Repo row is missing.
func (r ReviewRun) RepoDisplay() string {
	if r.RepoOwner != "" && r.RepoName != "" {
		return r.RepoOwner + "/" + r.RepoName
	}
	return strconv.FormatInt(r.RepoID, 10)
}

// LLMDisplay is the provider/model snapshot for UI, or empty when unset.
func (r ReviewRun) LLMDisplay() string {
	if r.LLMProviderName == "" && r.LLMModelName == "" {
		return ""
	}
	if r.LLMProviderName != "" && r.LLMModelName != "" {
		return r.LLMProviderName + " / " + r.LLMModelName
	}
	return r.LLMProviderName + r.LLMModelName
}

const DefaultMaxChangedLines = 5000

type GlobalSettings struct {
	MaxChangedLines        int       `json:"max_changed_lines"`
	PollIntervalSeconds    int       `json:"poll_interval_seconds"`
	MinPollIntervalSeconds int       `json:"min_poll_interval_seconds"`
	MaxConcurrentReviews   int       `json:"max_concurrent_reviews"`
	ReviewRunRetentionDays int       `json:"review_run_retention_days"`
	UILanguage             string    `json:"ui_language"`
	ReviewLanguage         string    `json:"review_language"`
	DefaultLLMRotation     []LLMPair `json:"default_llm_rotation,omitempty"`
}

func NormalizeUILanguage(s string) string {
	if s == "en" {
		return "en"
	}
	return "ja"
}

func NormalizeReviewLanguage(s string) string {
	switch s {
	case "English", "Chinese":
		return s
	default:
		return "Japanese"
	}
}

func (gs GlobalSettings) WithDefaults() GlobalSettings {
	if gs.PollIntervalSeconds < 1 {
		gs.PollIntervalSeconds = 300
	}
	if gs.MinPollIntervalSeconds < 1 {
		gs.MinPollIntervalSeconds = 120
	}
	if gs.MaxConcurrentReviews < 1 {
		gs.MaxConcurrentReviews = 2
	}
	if gs.ReviewRunRetentionDays < 1 {
		gs.ReviewRunRetentionDays = 30
	}
	gs.UILanguage = NormalizeUILanguage(gs.UILanguage)
	gs.ReviewLanguage = NormalizeReviewLanguage(gs.ReviewLanguage)
	return gs
}

func Open(path string, key []byte) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{db: db, key: key}
	if err := s.ensureDefaults(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) ensureDefaults(ctx context.Context) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM global_settings`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return s.migrate(ctx)
	}
	gs := GlobalSettings{
		MaxChangedLines:        DefaultMaxChangedLines,
		PollIntervalSeconds:    300,
		MinPollIntervalSeconds: 120,
		MaxConcurrentReviews:   2,
		ReviewRunRetentionDays: 30,
		UILanguage:             "ja",
		ReviewLanguage:         "Japanese",
	}.WithDefaults()
	b, _ := json.Marshal(gs)
	_, err := s.db.ExecContext(ctx, `INSERT INTO global_settings(key, value) VALUES ('settings', ?)`, string(b))
	return err
}

func (s *Store) migrate(ctx context.Context) error {
	for _, stmt := range []string{
		`ALTER TABLE review_runs ADD COLUMN is_backfill INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE repos ADD COLUMN review_language TEXT`,
		`ALTER TABLE repos ADD COLUMN approve_on_zero_findings INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE repos ADD COLUMN llm_rotation TEXT`,
		`ALTER TABLE repos ADD COLUMN ocr_background_file TEXT`,
		`ALTER TABLE review_runs ADD COLUMN llm_provider_name TEXT`,
		`ALTER TABLE review_runs ADD COLUMN llm_model_name TEXT`,
		`ALTER TABLE review_runs DROP COLUMN summary_total_count`,
		`ALTER TABLE pr_snapshots DROP COLUMN last_reviewed_head_sha`,
		`ALTER TABLE pr_snapshots DROP COLUMN last_run_id`,
		`DROP TABLE IF EXISTS llm_rotation_cursors`,
		`ALTER TABLE llm_provider_models ADD COLUMN source TEXT NOT NULL DEFAULT 'manual' CHECK(source IN ('api', 'manual'))`,
		`ALTER TABLE llm_provider_models ADD COLUMN is_new INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE llm_providers ADD COLUMN extra_headers TEXT`,
	} {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			msg := strings.ToLower(err.Error())
			if strings.Contains(msg, "duplicate column") || strings.Contains(msg, "no such column") {
				continue
			}
			return fmt.Errorf("migration %q: %w", stmt, err)
		}
	}
	return s.migrateRunStatuses(ctx)
}

func (s *Store) GetGlobalSettings(ctx context.Context) (GlobalSettings, error) {
	return getGlobalSettingsDB(ctx, s.db)
}

func getGlobalSettingsTx(ctx context.Context, tx *sql.Tx) (GlobalSettings, error) {
	return getGlobalSettingsDB(ctx, tx)
}

func getGlobalSettingsDB(ctx context.Context, exec interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}) (GlobalSettings, error) {
	var raw string
	err := exec.QueryRowContext(ctx, `SELECT value FROM global_settings WHERE key = 'settings'`).Scan(&raw)
	if err != nil {
		return GlobalSettings{}, err
	}
	// Older settings lack this key. An explicit zero disables the limit.
	gs := GlobalSettings{MaxChangedLines: DefaultMaxChangedLines}
	if err := json.Unmarshal([]byte(raw), &gs); err != nil {
		return GlobalSettings{}, err
	}
	return gs.WithDefaults(), nil
}

func (s *Store) SaveGlobalSettings(ctx context.Context, gs GlobalSettings) error {
	if gs.MaxChangedLines < 0 {
		return fmt.Errorf("invalid max_changed_lines")
	}
	nextRot := gs.EffectiveLLMRotation()
	if len(nextRot) == 0 {
		return fmt.Errorf("global llm rotation set cannot be empty")
	}
	if err := ValidateLLMRotation(nextRot); err != nil {
		return err
	}
	if err := s.assertLLMRotationSelectable(ctx, nextRot); err != nil {
		return err
	}
	return persistGlobalSettingsDB(ctx, s.db, gs)
}

func persistGlobalSettingsDB(ctx context.Context, exec sqlExecContext, gs GlobalSettings) error {
	gs = gs.WithDefaults()
	b, err := json.Marshal(gs)
	if err != nil {
		return err
	}
	_, err = exec.ExecContext(ctx, `UPDATE global_settings SET value = ? WHERE key = 'settings'`, string(b))
	return err
}

type sqlExecContext interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s *Store) encryptPAT(pat string) (string, error) {
	if pat == "" {
		return "", nil
	}
	return crypto.Encrypt(s.key, []byte(pat))
}

func (s *Store) decryptPAT(enc string) (string, error) {
	if enc == "" {
		return "", nil
	}
	b, err := crypto.Decrypt(s.key, enc)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (s *Store) RepoPAT(ctx context.Context, repoID int64) (string, error) {
	var repoEnc, hostEnc sql.NullString
	err := s.db.QueryRowContext(ctx, `
		SELECT r.repo_pat_encrypted, h.host_pat_encrypted
		FROM repos r JOIN git_hosts h ON h.id = r.git_host_id
		WHERE r.id = ?`, repoID).Scan(&repoEnc, &hostEnc)
	if err != nil {
		return "", err
	}
	if repoEnc.Valid && repoEnc.String != "" {
		return s.decryptPAT(repoEnc.String)
	}
	if hostEnc.Valid && hostEnc.String != "" {
		return s.decryptPAT(hostEnc.String)
	}
	return "", fmt.Errorf("no PAT configured for repo %d", repoID)
}

func (s *Store) CreateGitHost(ctx context.Context, h GitHost, pat string) (int64, error) {
	enc, err := s.encryptPAT(pat)
	if err != nil {
		return 0, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO git_hosts(name, kind, api_base_url, web_base_url, host_pat_encrypted, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		h.Name, h.Kind, h.APIBaseURL, h.WebBaseURL, nullStr(enc), now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateGitHost(ctx context.Context, h GitHost, pat string, clearPAT bool) error {
	now := time.Now().UTC().Format(time.RFC3339)
	setPAT, clear := 0, 0
	enc := ""
	if pat != "" {
		e, err := s.encryptPAT(pat)
		if err != nil {
			return err
		}
		setPAT, enc = 1, e
	} else if clearPAT {
		clear = 1
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE git_hosts SET name=?, kind=?, api_base_url=?, web_base_url=?,
			host_pat_encrypted=CASE WHEN ?=1 THEN ? WHEN ?=1 THEN NULL ELSE host_pat_encrypted END,
			updated_at=?
		WHERE id=?`,
		h.Name, h.Kind, h.APIBaseURL, h.WebBaseURL, setPAT, enc, clear, now, h.ID)
	return err
}

func (s *Store) ListGitHosts(ctx context.Context) ([]GitHost, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, kind, api_base_url, web_base_url,
		       CASE WHEN host_pat_encrypted IS NOT NULL AND host_pat_encrypted != '' THEN 1 ELSE 0 END,
		       created_at, updated_at FROM git_hosts ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []GitHost
	for rows.Next() {
		var h GitHost
		var created, updated string
		var has int
		if err := rows.Scan(&h.ID, &h.Name, &h.Kind, &h.APIBaseURL, &h.WebBaseURL, &has, &created, &updated); err != nil {
			return nil, err
		}
		h.HasHostPAT = has == 1
		h.CreatedAt, _ = time.Parse(time.RFC3339, created)
		h.UpdatedAt, _ = time.Parse(time.RFC3339, updated)
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) GetGitHost(ctx context.Context, id int64) (GitHost, error) {
	var h GitHost
	var created, updated string
	var has int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, kind, api_base_url, web_base_url,
		       CASE WHEN host_pat_encrypted IS NOT NULL AND host_pat_encrypted != '' THEN 1 ELSE 0 END,
		       created_at, updated_at FROM git_hosts WHERE id=?`, id).
		Scan(&h.ID, &h.Name, &h.Kind, &h.APIBaseURL, &h.WebBaseURL, &has, &created, &updated)
	if err != nil {
		return GitHost{}, err
	}
	h.HasHostPAT = has == 1
	h.CreatedAt, _ = time.Parse(time.RFC3339, created)
	h.UpdatedAt, _ = time.Parse(time.RFC3339, updated)
	return h, nil
}

func (s *Store) CreateRepo(ctx context.Context, r Repo, pat string) (int64, error) {
	if err := s.assertLLMRotationSelectable(ctx, r.EffectiveLLMRotation()); err != nil {
		return 0, err
	}
	enc, err := s.encryptPAT(pat)
	if err != nil {
		return 0, err
	}
	rot, err := marshalLLMRotation(r.LLMRotation)
	if err != nil {
		return 0, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `
		INSERT INTO repos(git_host_id, owner, name, default_branch, trigger_label, poll_interval_seconds,
			repo_pat_encrypted, comment_mode, remove_label_after_review, approve_on_zero_findings,
			ocr_rule, ocr_requirement, ocr_background_file, review_language, llm_rotation,
			enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.GitHostID, r.Owner, r.Name, r.DefaultBranch, r.TriggerLabel, r.PollIntervalSeconds,
		nullStr(enc), r.CommentMode, b2i(r.RemoveLabelAfterReview), b2i(r.ApproveOnZeroFindings),
		nullStr(r.OCRRule), nullStr(r.OCRRequirement), nullStr(r.OCRBackgroundFile),
		nullStr(r.ReviewLanguage), rot,
		b2i(r.Enabled), now, now)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if r.TriggerLabel == AutoTrigger && r.InitialPoll != "" {
		if _, err = tx.ExecContext(ctx, `INSERT INTO initial_polls(repo_id,include_existing) VALUES(?,?)`, id, r.InitialPoll == InitialInclude); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}

func (s *Store) UpdateRepo(ctx context.Context, r Repo, pat string, clearPAT bool) error {
	if err := s.assertLLMRotationSelectable(ctx, r.EffectiveLLMRotation()); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	remove, approve, enabled := b2i(r.RemoveLabelAfterReview), b2i(r.ApproveOnZeroFindings), b2i(r.Enabled)
	setPAT, clear := 0, 0
	enc := ""
	if pat != "" {
		e, err := s.encryptPAT(pat)
		if err != nil {
			return err
		}
		setPAT, enc = 1, e
	} else if clearPAT {
		clear = 1
	}
	rot, err := marshalLLMRotation(r.LLMRotation)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `
		UPDATE repos SET git_host_id=?, owner=?, name=?, default_branch=?, trigger_label=?,
			poll_interval_seconds=?,
			repo_pat_encrypted=CASE WHEN ?=1 THEN ? WHEN ?=1 THEN NULL ELSE repo_pat_encrypted END,
			comment_mode=?, remove_label_after_review=?, approve_on_zero_findings=?,
			ocr_rule=?, ocr_requirement=?, ocr_background_file=?, review_language=?,
			llm_rotation=?, enabled=?, updated_at=?
		WHERE id=?`,
		r.GitHostID, r.Owner, r.Name, r.DefaultBranch, r.TriggerLabel, r.PollIntervalSeconds,
		setPAT, enc, clear,
		r.CommentMode, remove, approve, nullStr(r.OCRRule), nullStr(r.OCRRequirement),
		nullStr(r.OCRBackgroundFile), nullStr(r.ReviewLanguage),
		rot, enabled, now, r.ID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func scanRepo(scanner interface {
	Scan(dest ...any) error
}) (RepoView, error) {
	var rv RepoView
	var poll sql.NullInt64
	var lastPolled sql.NullString
	var remove, approve, enabled int
	var ocrRule, ocrReq, ocrBgFile, reviewLang, llmRotation sql.NullString
	var created, updated string
	err := scanner.Scan(
		&rv.ID, &rv.GitHostID, &rv.Owner, &rv.Name, &rv.DefaultBranch, &rv.TriggerLabel, &poll,
		&rv.CommentMode, &remove, &approve, &ocrRule, &ocrReq, &ocrBgFile, &reviewLang,
		&llmRotation, &enabled, &lastPolled, &created, &updated,
		&rv.HostName, &rv.HostKind,
	)
	if err != nil {
		return RepoView{}, err
	}
	if poll.Valid {
		v := int(poll.Int64)
		rv.PollIntervalSeconds = &v
	}
	rv.RemoveLabelAfterReview = remove == 1
	rv.ApproveOnZeroFindings = approve == 1
	rv.Enabled = enabled == 1
	if ocrRule.Valid {
		rv.OCRRule = ocrRule.String
	}
	if ocrReq.Valid {
		rv.OCRRequirement = ocrReq.String
	}
	if ocrBgFile.Valid {
		rv.OCRBackgroundFile = ocrBgFile.String
	}
	if reviewLang.Valid {
		rv.ReviewLanguage = reviewLang.String
	}
	pairs, err := parseLLMRotationJSON(llmRotation)
	if err != nil {
		pairs = nil // corrupt JSON: treat as empty rotation (follow Global)
	}
	rv.LLMRotation = pairs
	if lastPolled.Valid {
		t, _ := time.Parse(time.RFC3339, lastPolled.String)
		rv.LastPolledAt = &t
	}
	rv.CreatedAt, _ = time.Parse(time.RFC3339, created)
	rv.UpdatedAt, _ = time.Parse(time.RFC3339, updated)
	return rv, nil
}

func (s *Store) ListRepos(ctx context.Context) ([]RepoView, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.git_host_id, r.owner, r.name, r.default_branch, r.trigger_label, r.poll_interval_seconds,
			r.comment_mode, r.remove_label_after_review, r.approve_on_zero_findings, r.ocr_rule, r.ocr_requirement, r.ocr_background_file, r.review_language,
			r.llm_rotation,
			r.enabled, r.last_polled_at, r.created_at, r.updated_at, h.name, h.kind
		FROM repos r JOIN git_hosts h ON h.id = r.git_host_id
		ORDER BY h.name, r.owner, r.name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []RepoView
	for rows.Next() {
		rv, err := scanRepo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rv)
	}
	return out, rows.Err()
}

func (s *Store) GetRepo(ctx context.Context, id int64) (RepoView, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT r.id, r.git_host_id, r.owner, r.name, r.default_branch, r.trigger_label, r.poll_interval_seconds,
			r.comment_mode, r.remove_label_after_review, r.approve_on_zero_findings, r.ocr_rule, r.ocr_requirement, r.ocr_background_file, r.review_language,
			r.llm_rotation,
			r.enabled, r.last_polled_at, r.created_at, r.updated_at, h.name, h.kind
		FROM repos r JOIN git_hosts h ON h.id = r.git_host_id
		WHERE r.id=?`, id)
	return scanRepo(row)
}

func (s *Store) MarkRepoPolled(ctx context.Context, repoID int64, t time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE repos SET last_polled_at=? WHERE id=?`, t.UTC().Format(time.RFC3339), repoID)
	return err
}

func (s *Store) GetPRSnapshot(ctx context.Context, repoID int64, prNumber int) (PRSnapshot, error) {
	var snap PRSnapshot
	var has int
	var updated string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, repo_id, pr_number, has_trigger_label, updated_at
		FROM pr_snapshots WHERE repo_id=? AND pr_number=?`, repoID, prNumber).
		Scan(&snap.ID, &snap.RepoID, &snap.PRNumber, &has, &updated)
	if err == sql.ErrNoRows {
		return PRSnapshot{RepoID: repoID, PRNumber: prNumber}, nil
	}
	if err != nil {
		return PRSnapshot{}, err
	}
	snap.HasTriggerLabel = has == 1
	snap.UpdatedAt, _ = time.Parse(time.RFC3339, updated)
	return snap, nil
}

func (s *Store) SavePRSnapshot(ctx context.Context, snap PRSnapshot) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO pr_snapshots(repo_id, pr_number, has_trigger_label, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(repo_id, pr_number) DO UPDATE SET
			has_trigger_label=excluded.has_trigger_label,
			updated_at=excluded.updated_at`,
		snap.RepoID, snap.PRNumber, b2i(snap.HasTriggerLabel), now)
	return err
}

func (s *Store) CreateReviewRun(ctx context.Context, run ReviewRun) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO review_runs(repo_id, pr_number, head_sha, base_ref, status, trigger_kind, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		run.RepoID, run.PRNumber, run.HeadSHA, run.BaseRef, run.Status, run.TriggerKind, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateReviewRun(ctx context.Context, run ReviewRun) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE review_runs SET head_sha=?, base_ref=?, status=?, error_message=?, comment_url=?, ocr_output_path=?,
			llm_provider_name=?, llm_model_name=?, started_at=?, finished_at=?
		WHERE id=?`,
		run.HeadSHA, run.BaseRef, run.Status, nullStr(run.ErrorMessage), nullStr(run.CommentURL), nullStr(run.OCROutputPath),
		nullStr(run.LLMProviderName), nullStr(run.LLMModelName),
		formatTime(run.StartedAt), formatTime(run.FinishedAt), run.ID)
	return err
}

func (s *Store) ListReviewRuns(ctx context.Context, repoID int64, limit int) ([]ReviewRun, error) {
	q := reviewRunListSelect
	var rows *sql.Rows
	var err error
	if repoID > 0 {
		q += ` WHERE rr.repo_id=? ORDER BY rr.id DESC LIMIT ?`
		rows, err = s.db.QueryContext(ctx, q, repoID, limit)
	} else {
		q += ` ORDER BY rr.id DESC LIMIT ?`
		rows, err = s.db.QueryContext(ctx, q, limit)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanReviewRuns(rows)
}

func (s *Store) GetReviewRun(ctx context.Context, id int64) (ReviewRun, error) {
	row := s.db.QueryRowContext(ctx, reviewRunListSelect+`
		WHERE rr.id=?`, id)
	return scanReviewRun(row)
}

func scanReviewRuns(rows *sql.Rows) ([]ReviewRun, error) {
	var out []ReviewRun
	for rows.Next() {
		r, err := scanReviewRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanReviewRun(scanner interface {
	Scan(dest ...any) error
}) (ReviewRun, error) {
	var r ReviewRun
	var errMsg, commentURL, ocrPath, llmProvider, llmModel sql.NullString
	var repoOwner, repoName sql.NullString
	var started, finished, created sql.NullString
	err := scanner.Scan(
		&r.ID, &r.RepoID, &r.PRNumber, &r.HeadSHA, &r.BaseRef, &r.Status, &r.TriggerKind,
		&errMsg, &commentURL, &ocrPath, &llmProvider, &llmModel,
		&started, &finished, &created,
		&repoOwner, &repoName,
	)
	if err != nil {
		return ReviewRun{}, err
	}
	if errMsg.Valid {
		r.ErrorMessage = errMsg.String
	}
	if commentURL.Valid {
		r.CommentURL = commentURL.String
	}
	if ocrPath.Valid {
		r.OCROutputPath = ocrPath.String
	}
	if llmProvider.Valid {
		r.LLMProviderName = llmProvider.String
	}
	if llmModel.Valid {
		r.LLMModelName = llmModel.String
	}
	if repoOwner.Valid {
		r.RepoOwner = repoOwner.String
	}
	if repoName.Valid {
		r.RepoName = repoName.String
	}
	r.StartedAt = parseTime(started)
	r.FinishedAt = parseTime(finished)
	if created.Valid {
		t, _ := time.Parse(time.RFC3339, created.String)
		r.CreatedAt = t
	}
	return r, nil
}

// HasActiveReviewRun reports whether a pending or running run exists for repo+PR.
// Production scheduling uses CreatePendingReviewRunIfAbsent; this helper supports tests.
func (s *Store) HasActiveReviewRun(ctx context.Context, repoID int64, prNumber int) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM review_runs
		WHERE repo_id=? AND pr_number=? AND status IN ('pending', 'running')`,
		repoID, prNumber).Scan(&n)
	return n > 0, err
}

// CreatePendingReviewRunIfAbsent inserts a pending run when none is active for repo+PR.
func (s *Store) CreatePendingReviewRunIfAbsent(ctx context.Context, run ReviewRun) (int64, bool, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO review_runs(repo_id, pr_number, head_sha, base_ref, status, trigger_kind, created_at)
		SELECT ?, ?, ?, ?, 'pending', ?, ?
		WHERE NOT EXISTS (
			SELECT 1 FROM review_runs
			WHERE repo_id=? AND pr_number=? AND status IN ('pending', 'running')
		) AND NOT EXISTS (
			SELECT 1 FROM review_exclusions WHERE repo_id=? AND pr_number=?
		)`,
		run.RepoID, run.PRNumber, run.HeadSHA, run.BaseRef, run.TriggerKind, now,
		run.RepoID, run.PRNumber, run.RepoID, run.PRNumber)
	if err != nil {
		return 0, false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, false, err
	}
	if n == 0 {
		if run.TriggerKind == "manual" {
			var excluded bool
			if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM review_exclusions WHERE repo_id=? AND pr_number=?)`, run.RepoID, run.PRNumber).Scan(&excluded); err != nil {
				return 0, false, err
			}
			if excluded {
				return 0, false, fmt.Errorf("PR #%d is excluded from review", run.PRNumber)
			}
		}
		return 0, false, nil
	}
	id, err := res.LastInsertId()
	return id, true, err
}

func (s *Store) ClaimNextPendingReviewRun(ctx context.Context) (ReviewRun, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ReviewRun{}, false, err
	}
	defer func() { _ = tx.Rollback() }()

	// Acquire the write lock before selecting a candidate. A concurrent
	// poll must not invalidate a deferred read transaction during promotion.
	var id int64
	err = tx.QueryRowContext(ctx, `UPDATE review_runs SET status='running',started_at=?
 WHERE id=(
     SELECT rr.id FROM review_runs rr
     WHERE rr.status='pending'
       AND rr.repo_id NOT IN (SELECT repo_id FROM review_runs WHERE status='running')
       AND (rr.is_backfill=0 OR NOT EXISTS (
           SELECT 1 FROM review_runs WHERE status='running' AND is_backfill=1))
     ORDER BY rr.is_backfill, rr.created_at ASC, rr.id ASC
     LIMIT 1
 ) RETURNING id`, time.Now().UTC().Format(time.RFC3339)).Scan(&id)
	if err == sql.ErrNoRows {
		return ReviewRun{}, false, nil
	}
	if err != nil {
		return ReviewRun{}, false, err
	}
	run, err := scanReviewRun(tx.QueryRowContext(ctx, reviewRunListSelect+` WHERE rr.id=?`, id))
	if err != nil {
		return ReviewRun{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return ReviewRun{}, false, err
	}
	return run, true, nil
}

func (s *Store) FailInterruptedReviewRuns(ctx context.Context, reason string) (int64, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		UPDATE review_runs
		SET status='failed', error_message=?, finished_at=?
		WHERE status='running'`, reason, now)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) PurgeOldReviewRuns(ctx context.Context, retentionDays int) (int64, error) {
	cutoff := time.Now().UTC().AddDate(0, 0, -retentionDays).Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `DELETE FROM review_runs WHERE status IN ('failed','success','skipped','superseded') AND created_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func formatTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

func parseTime(v sql.NullString) *time.Time {
	if !v.Valid || v.String == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, v.String)
	if err != nil {
		return nil
	}
	return &t
}

func (s *Store) CountReviewRunsByStatus(ctx context.Context, status string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM review_runs WHERE status=?`, status).Scan(&n)
	return n, err
}

func (s *Store) CountReviewRunsByStatusSince(ctx context.Context, status string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM review_runs
		WHERE status=? AND COALESCE(finished_at, created_at) >= ?`,
		status, since.UTC().Format(time.RFC3339)).Scan(&n)
	return n, err
}

func (s *Store) CountReviewRunsByStatuses(ctx context.Context, statuses ...string) (int, error) {
	if len(statuses) == 0 {
		return 0, nil
	}
	placeholders := make([]string, len(statuses))
	args := make([]any, len(statuses))
	for i, st := range statuses {
		placeholders[i] = "?"
		args[i] = st
	}
	q := fmt.Sprintf(`SELECT COUNT(*) FROM review_runs WHERE status IN (%s)`, strings.Join(placeholders, ","))
	var n int
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

func (s *Store) ListFailedReviewRunsSince(ctx context.Context, since time.Time, limit int) ([]ReviewRun, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, reviewRunListSelect+`
		WHERE rr.status='failed' AND COALESCE(rr.finished_at, rr.created_at) >= ?
		ORDER BY rr.id DESC
		LIMIT ?`, since.UTC().Format(time.RFC3339), limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanReviewRuns(rows)
}

func (s *Store) ListFailedReviewRuns(ctx context.Context, limit int) ([]ReviewRun, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, reviewRunListSelect+`
		WHERE rr.status='failed'
		ORDER BY rr.id DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanReviewRuns(rows)
}
