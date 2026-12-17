CREATE TABLE IF NOT EXISTS global_settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS git_hosts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    kind TEXT NOT NULL CHECK (kind IN ('github', 'gitea')),
    api_base_url TEXT NOT NULL,
    web_base_url TEXT NOT NULL,
    host_pat_encrypted TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS llm_providers (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    provider_key TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('builtin', 'custom')),
    api_base_url TEXT,
    protocol TEXT,
    api_key_encrypted TEXT,
    extra_headers TEXT,
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS llm_provider_models (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    provider_id INTEGER NOT NULL REFERENCES llm_providers(id) ON DELETE CASCADE,
    model_name TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    sort_order INTEGER NOT NULL DEFAULT 0,
    source TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('api', 'manual')),
    is_new INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE (provider_id, model_name)
);

CREATE TABLE IF NOT EXISTS repos (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    git_host_id INTEGER NOT NULL REFERENCES git_hosts(id) ON DELETE CASCADE,
    owner TEXT NOT NULL,
    name TEXT NOT NULL,
    default_branch TEXT NOT NULL DEFAULT 'main',
    trigger_label TEXT NOT NULL,
    poll_interval_seconds INTEGER,
    repo_pat_encrypted TEXT,
    comment_mode TEXT NOT NULL DEFAULT 'inline' CHECK (comment_mode IN ('inline', 'comment')),
    remove_label_after_review INTEGER NOT NULL DEFAULT 0,
    approve_on_zero_findings INTEGER NOT NULL DEFAULT 0,
    ocr_rule TEXT,
    ocr_requirement TEXT,
    ocr_background_file TEXT,
    review_language TEXT,
    llm_rotation TEXT,
    enabled INTEGER NOT NULL DEFAULT 1,
    last_polled_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE (git_host_id, owner, name)
);

CREATE TABLE IF NOT EXISTS pr_snapshots (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    pr_number INTEGER NOT NULL,
    has_trigger_label INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL,
    UNIQUE (repo_id, pr_number)
);

CREATE TABLE IF NOT EXISTS review_runs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    pr_number INTEGER NOT NULL,
    head_sha TEXT NOT NULL,
    base_ref TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'running', 'success', 'failed', 'skipped', 'superseded')),
    trigger_kind TEXT NOT NULL CHECK (trigger_kind IN ('label', 'manual')),
    is_backfill INTEGER NOT NULL DEFAULT 0,
    error_message TEXT,
    comment_url TEXT,
    ocr_output_path TEXT,
    llm_provider_name TEXT,
    llm_model_name TEXT,
    started_at TEXT,
    finished_at TEXT,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_review_runs_repo ON review_runs(repo_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_review_runs_status ON review_runs(status);
CREATE INDEX IF NOT EXISTS idx_repos_host ON repos(git_host_id);
CREATE INDEX IF NOT EXISTS idx_llm_models_provider ON llm_provider_models(provider_id);

-- Persists across run retention and process restarts. A failed attempt never
-- advances the successful diff base or re-queues the same revision forever.
CREATE TABLE IF NOT EXISTS auto_review_state (
    repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    pr_number INTEGER NOT NULL,
    last_attempt TEXT NOT NULL DEFAULT '',
    last_success TEXT NOT NULL DEFAULT '',
    base_ref TEXT NOT NULL DEFAULT '',
    published TEXT NOT NULL DEFAULT '[]',
    PRIMARY KEY (repo_id, pr_number)
);


CREATE TABLE IF NOT EXISTS feishu_hooks (
    repo_id INTEGER PRIMARY KEY REFERENCES repos(id) ON DELETE CASCADE,
    encrypted TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS feishu_app (
    id INTEGER PRIMARY KEY CHECK (id=1),
    encrypted TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS initial_polls (
    repo_id INTEGER PRIMARY KEY REFERENCES repos(id) ON DELETE CASCADE,
    include_existing INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS open_pulls (
    repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    pr_number INTEGER NOT NULL,
    title TEXT NOT NULL,
    draft INTEGER NOT NULL,
    head_sha TEXT NOT NULL,
    base_ref TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    observed_at TEXT NOT NULL,
    skipped INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (repo_id, pr_number)
);
CREATE INDEX IF NOT EXISTS idx_review_runs_pull ON review_runs(repo_id,pr_number,id);

-- Operator exclusions apply across pushes, reopens and run retention.
CREATE TABLE IF NOT EXISTS review_exclusions (
    repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    pr_number INTEGER NOT NULL CHECK (pr_number > 0),
    PRIMARY KEY (repo_id, pr_number)
);

-- A NULL lease marks a sent notification. Only the event key is retained.
CREATE TABLE IF NOT EXISTS webhook_deliveries (
    repo_id INTEGER NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    event_key TEXT NOT NULL,
    lease_until REAL,
    PRIMARY KEY (repo_id, event_key)
) WITHOUT ROWID;
