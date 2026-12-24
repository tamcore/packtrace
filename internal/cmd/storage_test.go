package cmd

import (
	"bytes"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/pgtest"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	unreachable = "postgres://canary:canary@127.0.0.1:1/canary?sslmode=disable"
	copyName    = "copy-to-postgres"
	statsName   = "stats"
	dryRun      = "Dry run"
	offline     = "cannot connect to PostgreSQL"
	dumpTool    = "pg_dump"
)

func TestDatabaseURL(t *testing.T) {
	file := filepath.Join(t.TempDir(), "url")
	if err := os.WriteFile(file, []byte(unreachable+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := databaseURL(); got != "" || err != nil {
		t.Fatal("SQLite needs no setting", err)
	}
	for name, c := range map[string]struct {
		env  map[string]string
		want string
	}{
		"variable":     {map[string]string{envURL: unreachable}, unreachable},
		"file":         {map[string]string{envFile: file}, unreachable},
		"both":         {map[string]string{envURL: unreachable, envFile: file}, ""},
		"empty":        {map[string]string{envURL: " "}, ""},
		"missing file": {map[string]string{envFile: file + "canary"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			got, err := databaseURL()
			if got != c.want || (err == nil) != (c.want != "") {
				t.Error("wrong setting")
			}
			if err != nil && strings.Contains(err.Error(), "canary") {
				t.Error("the error shows the setting")
			}
		})
	}
}

func TestUnreachablePostgresFailsWithoutItsURL(t *testing.T) {
	dir := t.TempDir()
	seedData(t, dir)
	t.Setenv(envURL, unreachable)
	for line, want := range map[string]string{
		statsName:                   offline,
		"retention --older-than 1d": offline,
		copyName:                    offline,
		"backup --out x.db":         dumpTool,
		"restore --from x.db":       dumpTool,
		"restore --from x.db --yes": dumpTool,
	} {
		args := strings.Fields(line)
		var out bytes.Buffer
		code := commands[args[0]](append([]string{dataFlag, dir}, args[1:]...), &out, &out)
		if code != 1 || !strings.Contains(out.String(), want) || strings.Contains(out.String(), "canary") {
			t.Errorf("%s: %d", line, code)
		}
	}
	if code := setupCode([]string{vinFlag, testVIN}, &bytes.Buffer{}); code != 1 {
		t.Error("setup code", code)
	}
	if code := runServer([]string{dataFlag, dir}); code != 1 {
		t.Error("serve", code)
	}
}

func TestCopyUsage(t *testing.T) {
	var out bytes.Buffer
	if code := copyToPostgres(nil, &out, &out); code != 2 || !strings.Contains(out.String(), envURL) {
		t.Error("copy without a target", code, out.String())
	}
	t.Setenv(envURL, unreachable)
	if code := copyToPostgres([]string{"extra"}, &out, &out); code != 2 {
		t.Error(code)
	}
}

func TestCommandsWithPostgres(t *testing.T) {
	dir := t.TempDir()
	dsn := pgtest.DSN(t, dir)
	if dsn == "" {
		t.Skip("needs " + pgtest.Env)
	}
	idA, idB := seedData(t, dir)
	t.Setenv(envURL, dsn)
	expand := strings.NewReplacer("{a}", vinA, "{b}", vinB, "{ida}", idA, "{idb}", idB)
	var log bytes.Buffer
	for _, s := range []step{
		{copyName, 0, dryRun},
		{statsName, 0, "under 30 days   0"},
		{"admin-code", 1, "there is no admin"},
		{"admin-code --login nobody", 1, "no admin has this username"},
		{copyName + " --yes", 0, "Copied and verified"},
		{copyName + " --yes", 0, "already has the same data"},
		{statsName, 0, "under 30 days   2"},
		{"delete --vin {a} --report {idb} --yes", 1, "not found"},
		{"delete --vin {a} --report {ida} --scope sources --yes", 0, "Removed"},
		{copyName, exitConflict, "already has other data"},
		{"retention --older-than 36h --yes", 0, "1 reports"},
		{"delete --scope tests --yes --vin {b}", 0, "Deleted 1"},
		{"delete --vin {b} --report {idb} --yes", 0, "Deleted"},
		{"delete --vin {b}", 0, "Entered battery tests: 0"},
	} {
		args := strings.Fields(expand.Replace(s.line))
		var out bytes.Buffer
		got := commands[args[0]](append([]string{dataFlag, dir}, args[1:]...), &out, &out)
		log.Write(out.Bytes())
		if got != s.code || !strings.Contains(out.String(), s.want) {
			t.Fatalf("%s: %d, want %q", s.line, got, s.want)
		}
	}
	for i, secret := range []string{vinA, vinB, gps, provider, "Latitude", "7K9W", dsn, "postgres://"} {
		if strings.Contains(log.String(), secret) {
			t.Error("operator output contains secret", i)
		}
	}
	wantUsableCopy(t, dsn)
}

func wantUsableCopy(t *testing.T, dsn string) {
	t.Helper()
	if code := setupCode([]string{vinFlag, vinA}, &bytes.Buffer{}); code != 0 {
		t.Fatal("setup code", code)
	}
	db, err := store.OpenPostgres(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	v, _ := store.VehicleFor(vinA)
	if ref, err := db.Preference(t.Context(), v); err != nil || ref == nil {
		t.Error("the profile was not copied", err)
	}
	if _, err = db.Unlock(t.Context(), v, "", time.Now()); err != nil {
		t.Error(err)
	}
}

// withOldReport writes what the refusal looks at: a report in the tables of schema 10.
func withOldReport(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "packtrace.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"reports", "confirmations", "dashboards", "captures", "profile_preferences",
		"independent_tests"} {
		if _, err = db.ExecContext(t.Context(), "CREATE TABLE "+table+"(id)"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.ExecContext(t.Context(), "INSERT INTO reports VALUES('canary'); PRAGMA user_version=10"); err != nil ||
		db.Close() != nil {
		t.Fatal(err)
	}
	return dir
}

func TestOldDatabaseTellsTheOperatorWhatToDo(t *testing.T) {
	dir := withOldReport(t)
	for _, line := range []string{statsName, "retention --older-than 9d", "backup --out x.db", "delete --vin " + vinA} {
		var out, log bytes.Buffer
		args := strings.Fields(line)
		if code := commands[args[0]](append(args[1:], dataFlag, dir), &out, &log); code != 1 || out.Len() != 0 ||
			strings.TrimSpace(log.String()) != store.ErrOldData.Error() {
			t.Errorf("%s: %d %s %s", line, code, out.String(), log.String())
		}
	}
	if setupCode([]string{"--vin", vinA, dataFlag, dir}, io.Discard) != 1 || runServer([]string{dataFlag, dir}) != 1 {
		t.Error("started with old data")
	}
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "packtrace.db"), []byte("canary, no database"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := openStore(broken); err == nil || err.Error() != "cannot open state directory" {
		t.Error("another error reached the operator", err)
	}
}
