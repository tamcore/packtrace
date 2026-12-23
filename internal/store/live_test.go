package store

import (
	"errors"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// tableDigest describes the data of both vehicles without the sessions, which this test opens itself.
func tableDigest(t *testing.T, db *Store) string {
	t.Helper()
	const query = `SELECT (SELECT group_concat(id||vehicle||coalesce(name,'')) FROM reports)||'|'||
(SELECT count(*) FROM confirmations)||'|'||(SELECT count(*) FROM dashboards)||'|'||
(SELECT group_concat(report||captured||created) FROM captures)||'|'||
(SELECT group_concat(vehicle||variant||version) FROM profile_preferences)||'|'||
(SELECT group_concat(id||revision||data) FROM independent_tests)||'|'||
(SELECT group_concat(vehicle||hash) FROM credentials)`
	var out string
	if err := db.db.QueryRowContext(t.Context(), query).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// endedSessions returns tokens that must not write for a. a has the password hash.
func endedSessions(t *testing.T, db *Store, a, b Vehicle, hash string, now time.Time) map[string]string {
	t.Helper()
	code, err := db.IssueSetupCode(t.Context(), a, now)
	if err != nil {
		t.Fatal(err)
	}
	replaced := session(t, db, a)
	if _, err = db.Enroll(t.Context(), a, code, hash, now); err != nil {
		t.Fatal(err)
	}
	closed, other := session(t, db, a), session(t, db, b)
	if err = db.Lock(t.Context(), closed); err != nil {
		t.Fatal(err)
	}
	// This comes last, because opening a vehicle removes expired sessions.
	expired, err := db.Unlock(t.Context(), a, hash, now.Add(-TTL))
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"closed": closed, "replaced by a password": replaced, "expired": expired,
		"of a vehicle with the same suffix": other, "unknown": "x", "missing": ""}
}

// webWrites has every store method that writes for a web request on an open vehicle.
func webWrites(t *testing.T, db *Store, v Vehicle, now time.Time, report, entry, hash string) map[string]func(
	token string) error {
	t.Helper()
	ctx := t.Context()
	r, raw := snapshot(t)
	return map[string]func(string) error{
		"Import": func(token string) error {
			_, err := db.Import(ctx, token, v, now, r, assumed(t), raw, "")
			return err
		},
		"Rename":  func(token string) error { return db.Rename(ctx, token, v, now, report, tripName) },
		"Confirm": func(token string) error { return db.Confirm(ctx, token, v, now, report, Bounds{}) },
		"SetDashboard": func(token string) error {
			return db.SetDashboard(ctx, token, v, now, report, Bounds{}, battery.Dashboard{Start: 90, End: 20})
		},
		"CorrectCapture": func(token string) error {
			return db.CorrectCapture(ctx, token, v, now, report, "2026-01-02")
		},
		"CorrectCapture without a date": func(token string) error {
			return db.CorrectCapture(ctx, token, v, now, report, "")
		},
		"Remember": func(token string) error {
			return db.Remember(ctx, token, v, now, battery.Ref{ID: "synthetic-b", Version: 1})
		},
		"Forget": func(token string) error { return db.Forget(ctx, token, v, now) },
		"AddTest": func(token string) error {
			_, err := db.AddTest(ctx, token, v, now, workshop("2026-05-02"))
			return err
		},
		"UpdateTest": func(token string) error {
			return db.UpdateTest(ctx, token, v, now, entry, 1, workshop("2026-05-02"))
		},
		"RemoveTest": func(token string) error { return db.RemoveTest(ctx, token, v, now, entry, 1) },
		"SetPassword": func(token string) error {
			_, err := db.SetPassword(ctx, token, v, now, hash, "")
			return err
		},
	}
}

func TestEveryWebWriteNeedsALiveSession(t *testing.T) {
	now, hash := time.Now(), HashPassword("synthetic passphrase 1")
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	report, entry := seed(t, db, a, now), enter(t, db, a, workshop("2026-05-01"))
	seed(t, db, b, now)
	if err := db.Remember(t.Context(), session(t, db, a), a, now, assumed(t).Variant); err != nil {
		t.Fatal(err)
	}
	correct(t, db, a, report, correctedDay)
	ended := endedSessions(t, db, a, b, hash, now)
	before := tableDigest(t, db)
	for name, write := range webWrites(t, db, a, now, report, entry, hash) {
		for how, token := range ended {
			if err := write(token); !errors.Is(err, ErrDenied) {
				t.Errorf("%s with a session %s: %v", name, how, err)
			}
		}
	}
	if got := tableDigest(t, db); got != before {
		t.Errorf("got %s\nwant %s", got, before)
	}
}
