package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/tamcore/packtrace/internal/battery"
)

func wantUUIDv7(t *testing.T, id string) {
	t.Helper()
	if u, err := uuid.Parse(id); err != nil || u.String() != id || u[6]>>4 != 7 {
		t.Errorf("%q is no UUIDv7 in canonical form: %v", id, err)
	}
}

func TestEveryReportGetsAUUIDv7(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	r, raw := snapshot(t)
	batch := append(trips(t, 0, 1), Upload{Report: r, Profile: assumed(t), Raw: raw},
		Upload{Report: r, Profile: assumed(t), Raw: raw, Once: true})
	saved, err := db.Import(ctx, session(t, db, a), a, now, batch)
	if err != nil {
		t.Fatal(err)
	}
	wantUUIDv7(t, seed(t, db, a, now))
	for _, s := range saved {
		wantUUIDv7(t, s.ID)
	}
	code, err := db.IssueSetupCode(ctx, a, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{session(t, db, a), code, enter(t, db, a, workshop("2026-05-01"))} {
		if _, err := uuid.Parse(secret); err == nil {
			t.Error("a token, a code or a test has a UUID")
		}
	}
}

func TestEqualReportIDNeverReplacesARow(t *testing.T) {
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	id := seed(t, db, a, time.Now())
	before := content(t, db)
	for _, v := range []Vehicle{a, b} {
		err := db.exclusive(ctx, v.Key, func(tx *sql.Tx) error {
			return insert(ctx, tx, id, v, time.Now(), battery.Report{Kind: kindRecording}, assumed(t), rawPair(), "")
		})
		if err == nil {
			t.Error("stored a second report with the same ID")
		}
	}
	if !slices.Equal(content(t, db), before) {
		t.Error("the report changed")
	}
}

// otherForms has texts that can name the report for a lenient parser or for PostgreSQL, and texts that are no UUID.
func otherForms(id string) []string {
	return []string{strings.ToUpper(id), "{" + id + "}", "urn:uuid:" + id, strings.ReplaceAll(id, "-", ""), " " + id,
		id + " ", id[:35], id + "0", "", "other", randomID(), newReportID()}
}

func TestOnlyTheCanonicalIDFindsAReport(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	id := seed(t, db, a, now)
	token, before := session(t, db, a), content(t, db)
	uses := map[string]func(token, id string) error{
		"read": func(_, id string) error {
			_, _, err := db.Get(ctx, a, id, false)
			return err
		},
		"read with inputs": func(_, id string) error {
			_, _, err := db.Get(ctx, a, id, true)
			return err
		},
		"rename":  func(token, id string) error { return db.Rename(ctx, token, a, now, id, tripName) },
		"confirm": func(token, id string) error { return db.Confirm(ctx, token, a, now, id, Bounds{}) },
		"dashboard": func(token, id string) error {
			return db.SetDashboard(ctx, token, a, now, id, Bounds{}, battery.Dashboard{Start: 90, End: 20})
		},
		"corrected date": func(token, id string) error { return db.CorrectCapture(ctx, token, a, now, id, correctedDay) },
		"delete": func(_, id string) error {
			_, err := db.Remove(ctx, a, id, ScopeReport, true)
			return err
		},
	}
	for name, use := range uses {
		for _, other := range otherForms(id) {
			if err := use(token, other); !errors.Is(err, sql.ErrNoRows) {
				t.Errorf("%s of %q: %v", name, other, err)
			}
		}
	}
	for _, name := range []string{"rename", "confirm", "dashboard", "corrected date"} {
		if err := uses[name]("ended", "other"); !errors.Is(err, ErrDenied) {
			t.Errorf("%s tells about an ID without a session: %v", name, err)
		}
	}
	if !slices.Equal(content(t, db), before) {
		t.Error("a wrong ID changed the report")
	}
	if err := uses["read"](token, id); err != nil {
		t.Error("the canonical ID finds nothing", err)
	}
}

// These reads have no error for an unknown report.
func TestOnlyTheCanonicalIDFindsConfirmationsAndReadings(t *testing.T) {
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	id, token := seed(t, db, a, now), session(t, db, a)
	want, reading := Bounds{battery.Algorithm, 0, 900.5}, battery.Dashboard{Start: 90, End: 20}
	if err := errors.Join(db.Confirm(ctx, token, a, now, id, want),
		db.SetDashboard(ctx, token, a, now, id, want, reading)); err != nil {
		t.Fatal(err)
	}
	for _, other := range otherForms(id) {
		if got, err := db.Confirmed(ctx, a, other); err != nil || len(got) != 0 {
			t.Errorf("confirmations of %q: %v %v", other, got, err)
		}
		wantDashboard(t, db, a, other, want, nil)
	}
	if got, err := db.Confirmed(ctx, a, id); err != nil || !slices.Equal(got, []Bounds{want}) {
		t.Error("the canonical ID finds no confirmation", got, err)
	}
	wantDashboard(t, db, a, id, want, &reading)
}

func TestReportIDsSurviveARestore(t *testing.T) {
	sqliteOnly(t)
	ctx, now := t.Context(), time.Now()
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	want := []string{seed(t, db, a, now.Add(-time.Hour)), seed(t, db, a, now)}
	accountWithReport(t, db.db.pool, "first", a)
	before := withoutGrants(state(t, db.db.pool))
	file := filepath.Join(t.TempDir(), "backup.db")
	if _, err := db.Backup(ctx, file); err != nil {
		t.Fatal(err)
	}
	target, _ := live(t)
	if _, err := target.Restore(ctx, file); err != nil {
		t.Fatal(err)
	}
	wantState(t, target.db.pool, before)
	for _, id := range want {
		if !hasInputs(t, target, a, id) {
			t.Error("the ID changed")
		}
	}
}

// unreadable changes only the ID of a report, with its inputs and after their removal.
var unreadable = map[string]string{
	"malformed":                 "UPDATE reports SET id='canary'",
	"upper case":                "UPDATE reports SET id=upper(id)",
	"malformed without inputs":  "UPDATE reports SET id='canary',first_export=X'',inputs_expired=1",
	"upper case without inputs": "UPDATE reports SET id=upper(id),first_export=X'',inputs_expired=1",
}

func TestRestoreNeedsReadableReportIDs(t *testing.T) {
	sqliteOnly(t)
	for name, statement := range unreadable {
		t.Run(name, func(t *testing.T) {
			file := editedBackup(t, statement)
			before, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			target, intact := live(t)
			rows := state(t, target.db.pool)
			_, err = target.Restore(t.Context(), file)
			if !errors.Is(err, errReportID) {
				t.Error("restored a report that nobody can open", err)
			}
			wantNoCanary(t, err)
			wantState(t, target.db.pool, rows)
			intact()
			if _, err = Verify(t.Context(), file, t.TempDir()); !errors.Is(err, errReportID) {
				t.Error("the dry run accepted it", err)
			}
			if after, err := os.ReadFile(file); err != nil || !slices.Equal(after, before) {
				t.Error("the backup changed", err)
			}
		})
	}
}

func TestBackupNeedsReadableReportIDs(t *testing.T) {
	sqliteOnly(t)
	a, _ := vehicles(t)
	for name, statement := range unreadable {
		db, file := openDB(t, t.TempDir()), filepath.Join(t.TempDir(), "backup.db")
		seed(t, db, a, time.Now())
		put(t, db.db.pool, "DELETE FROM summaries") // they refer to the ID
		put(t, db.db.pool, statement)
		if _, err := db.Backup(t.Context(), file); !errors.Is(err, errReportID) {
			t.Errorf("%s: made a backup that cannot be restored: %v", name, err)
		}
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("%s: kept the refused backup: %v", name, err)
		}
	}
}

func TestCopyNeedsReadableReportIDs(t *testing.T) {
	a, _ := vehicles(t)
	for name, statement := range unreadable {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			dsn := postgresOnly(t, dir)
			seed(t, openLite(t, dir), a, time.Now())
			edit(t, filepath.Join(dir, databaseFile), statement)
			before := fileSum(t, dir)
			for _, apply := range []bool{false, true} {
				_, err := CopyToPostgres(t.Context(), dir, dsn, apply)
				if !errors.Is(err, errReportID) {
					t.Error("copied it", err)
				}
				wantNoCanary(t, err)
			}
			target, err := connectPostgres(t.Context(), dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = target.Close() }()
			if left := state(t, target); len(left) != 0 || fileSum(t, dir) != before {
				t.Error("the refused copy changed something", left)
			}
		})
	}
}
