package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

func edit(t *testing.T, file string, statements ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, q := range statements {
		if _, err = db.ExecContext(t.Context(), q); err != nil {
			t.Fatal(q, err)
		}
	}
}

func editedBackup(t *testing.T, statements ...string) string {
	t.Helper()
	src := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	seed(t, src, a, time.Now())
	out := filepath.Join(t.TempDir(), "backup.db")
	if _, err := src.Backup(t.Context(), out); err != nil {
		t.Fatal(err)
	}
	edit(t, out, statements...)
	return out
}

// live returns a database with everything a failed restore must keep, and a check for it.
func live(t *testing.T) (*Store, func()) {
	t.Helper()
	ctx := t.Context()
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	id := seed(t, db, a, time.Now())
	if err := db.Remember(ctx, session(t, db, a), a, time.Now(), assumed(t).Variant); err != nil {
		t.Fatal(err)
	}
	if err := db.Rename(ctx, session(t, db, a), a, time.Now(), id, tripName); err != nil {
		t.Fatal(err)
	}
	code, err := db.IssueSetupCode(ctx, a, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	hash := HashPassword("synthetic passphrase 1")
	token, err := db.Enroll(ctx, a, code, hash, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	_, want := snapshot(t)
	return db, func() {
		t.Helper()
		wantProfile(t, db, a, id, assumed(t))
		wantPreference(t, db, a, &battery.Shipped.Default)
		if got, err := db.Credential(ctx, a); err != nil || got != hash {
			t.Error("password lost", err)
		}
		if v, err := db.Lookup(ctx, token, time.Now()); err != nil || v != a {
			t.Error("session lost", err)
		}
		if e, raw, err := db.Get(ctx, a, id, true); err != nil || e.Name != tripName || !slices.Equal(raw, want) {
			t.Error("named report or inputs lost", err)
		}
	}
}

func TestRestoreRejectsBeforeReplacing(t *testing.T) {
	sqliteOnly(t)
	hollow := filepath.Join(t.TempDir(), "hollow.db")
	edit(t, hollow, "CREATE TABLE reports(result,engine,first_export,second_export,created)",
		fmt.Sprintf("PRAGMA user_version=%d", len(migrations)))
	for name, file := range map[string]string{
		"hollow":        hollow,
		"missing table": editedBackup(t, "DROP TABLE credentials"),
		"extra trigger": editedBackup(t,
			"CREATE TRIGGER x AFTER INSERT ON sessions BEGIN DELETE FROM reports; END"),
		"wrong version":        editedBackup(t, "PRAGMA user_version=3"),
		"broken result":        editedBackup(t, "UPDATE reports SET result=X'7B'"),
		"broken older result":  editedBackup(t, "UPDATE reports SET engine='v0.0.1@old',result=X'5B5D'"),
		"broken profile":       editedBackup(t, `UPDATE reports SET profile='{"Provenance":"default"}'`),
		"gross reference":      editedBackup(t, `UPDATE reports SET profile=replace(profile,'"net"','"gross"')`),
		"usable reference":     editedBackup(t, `UPDATE reports SET profile=replace(profile,'"net"','"usable"')`),
		"Ah reference":         editedBackup(t, `UPDATE reports SET profile=replace(profile,'"kWh"','"Ah"')`),
		"broken test":          editedBackup(t, "INSERT INTO independent_tests VALUES('x','v',1,1,'{}')"),
		"broken unsampled row": editedBackup(t, "UPDATE reports SET result=X'7B',first_export=X''"),
	} {
		t.Run(name, func(t *testing.T) {
			db, intact := live(t)
			if _, err := db.Restore(t.Context(), file); err == nil {
				t.Error("restored an invalid backup")
			}
			intact()
			if _, err := Verify(t.Context(), file, t.TempDir()); err == nil {
				t.Error("dry run accepted an invalid backup")
			}
		})
	}
}

func TestRestoreUpgradesOlderBackup(t *testing.T) {
	sqliteOnly(t)
	ctx := t.Context()
	a, _ := VehicleFor("TEST0000000000001")
	for version := 1; version <= len(migrations); version++ {
		dir, scratch := t.TempDir(), t.TempDir()
		id := seedSchema(t, dir, version, a)
		file := filepath.Join(dir, "packtrace.db")
		if sum, err := Verify(ctx, file, scratch); err != nil || sum.Version != version {
			t.Fatal(version, sum, err)
		}
		if left, _ := os.ReadDir(scratch); len(left) != 0 {
			t.Fatal("trial copy left behind", left)
		}
		db, _ := live(t)
		if _, err := db.Restore(ctx, file); err != nil {
			t.Fatal(version, err)
		}
		if _, raw, err := db.Get(ctx, a, id, true); err != nil || !slices.Equal(raw, rawPair()) {
			t.Fatal(version, raw, err)
		}
		profileAfterUpgrade(t, db, a, id)
	}
}
