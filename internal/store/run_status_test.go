package store

import (
	"strings"
	"testing"
)

func TestMigrateRunStatuses(t *testing.T) {
	st, create := pullFixture(t)
	repo := create("test", InitialSkip)
	ctx := t.Context()
	legacy := strings.Replace(schemaSQL, ", 'skipped', 'superseded'", "", 1)
	legacy = strings.Replace(legacy, "    is_backfill INTEGER NOT NULL DEFAULT 0,\n", "", 1)
	for _, stmt := range []string{
		"DROP TABLE review_runs", legacy,
		"ALTER TABLE review_runs ADD COLUMN is_backfill INTEGER NOT NULL DEFAULT 0",
	} {
		if _, err := st.db.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	run := ReviewRun{RepoID: repo.ID, PRNumber: 5, HeadSHA: "old", BaseRef: "main", TriggerKind: "manual", Status: "failed"}
	id, err := st.CreateReviewRun(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.db.ExecContext(ctx, `UPDATE review_runs SET is_backfill=1, error_message='old error',ocr_output_path='raw.json',llm_model_name='test'`); err != nil {
		t.Fatal(err)
	}
	last, err := st.CreateReviewRun(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.db.ExecContext(ctx, `DELETE FROM review_runs WHERE id=?`, last); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := st.migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.GetReviewRun(ctx, id)
	if err != nil || got.Status != "failed" || got.TriggerKind != TriggerBackfill || got.ErrorMessage != "old error" || got.OCROutputPath != "raw.json" || got.LLMModelName != "test" {
		t.Fatalf("lost history: %+v %v", got, err)
	}
	for _, status := range []string{RunSkipped, RunSuperseded} {
		run.Status = status
		if next, err := st.CreateReviewRun(ctx, run); err != nil || next <= last {
			t.Fatal(next, err)
		}
	}
	if n, err := st.CountReviewRunsByStatus(ctx, "failed"); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	var count int
	if err := st.db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_index_list('review_runs')`).Scan(&count); err != nil || count != 3 {
		t.Fatal(count, err)
	}
}
