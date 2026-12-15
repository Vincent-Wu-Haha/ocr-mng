package store

import "testing"

func TestExistingSettingsDefaultLineLimit(t *testing.T) {
	st, _ := pullFixture(t)
	ctx := t.Context()
	if _, err := st.db.ExecContext(ctx, `UPDATE global_settings SET value='{"poll_interval_seconds":90}' WHERE key='settings'`); err != nil {
		t.Fatal(err)
	}
	gs, err := st.GetGlobalSettings(ctx)
	if err != nil || gs.MaxChangedLines != 5000 || gs.PollIntervalSeconds != 90 {
		t.Fatal(gs, err)
	}
}
