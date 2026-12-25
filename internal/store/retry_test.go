package store

import (
	"testing"
	"time"
)

func TestRepeatedAttemptSavesOneReport(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	r, raw := snapshot(t)
	u := Upload{Report: r, Profile: assumed(t), Raw: raw, ID: NewReportID()}
	save := func(v Vehicle, u Upload) Saved {
		t.Helper()
		out, err := db.Import(t.Context(), session(t, db, v), v, time.Now(), []Upload{u})
		if err != nil {
			t.Fatal(err)
		}
		return out[0]
	}
	if got := save(a, u); got != (Saved{ID: u.ID}) {
		t.Error("first attempt", got)
	}
	if got := save(a, u); got != (Saved{u.ID, true}) {
		t.Error("second attempt", got)
	}
	if got := save(b, u); got.Known || got.ID == u.ID {
		t.Error("another vehicle needs an own report", got)
	}
	u.ID = NewReportID()
	if got := save(a, u); got != (Saved{ID: u.ID}) {
		t.Error("a new upload of the same file", got)
	}
	for v, want := range map[Vehicle]int{a: 2, b: 1} {
		if list, err := db.List(t.Context(), v); err != nil || len(list) != want {
			t.Error(len(list), "reports, want", want, err)
		}
	}
}
