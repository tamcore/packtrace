package store

import (
	"testing"
	"time"
)

// The user can also select another vehicle after a failure, and this save can lose its answer too.
func TestRepeatedAttemptSavesOneReportForEachVehicle(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, b := cars(t, db)
	r, raw := snapshot(t)
	u := Upload{Report: r, Profile: assumed(t), Raw: raw, Attempt: NewAttempt()}
	ids := map[string]bool{}
	for _, v := range []Vehicle{a, b, b, a} {
		out, err := db.Import(t.Context(), session(t, db, v), v, time.Now(), []Upload{u})
		if err != nil {
			t.Fatal(err)
		}
		if known := ids[out[0].ID]; out[0].Known != known || checkUUID(out[0].ID) != nil {
			t.Error("known", known, out[0])
		}
		ids[out[0].ID] = true
	}
	u.Attempt = NewAttempt()
	if out, err := db.Import(t.Context(), session(t, db, a), a, time.Now(), []Upload{u}); err != nil || out[0].Known {
		t.Error("a new upload of the same file needs an own report", out, err)
	}
	for v, want := range map[Vehicle]int{a: 2, b: 1} {
		if list, err := db.List(t.Context(), v); err != nil || len(list) != want {
			t.Error(len(list), "reports, want", want, err)
		}
	}
}
