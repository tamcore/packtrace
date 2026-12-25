package store

import (
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// webWrites has every store method that writes for a web request on a vehicle.
func webWrites(t *testing.T, db *Store, v Vehicle, now time.Time, report, entry string) map[string]func(
	token string) error {
	t.Helper()
	ctx := t.Context()
	r, raw := snapshot(t)
	return map[string]func(string) error{
		"Import": func(token string) error {
			batch := append(trips(t, 0, 1), Upload{Report: r, Profile: assumed(t), Raw: raw})
			_, err := db.Import(ctx, token, v, now, batch)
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
	}
}
