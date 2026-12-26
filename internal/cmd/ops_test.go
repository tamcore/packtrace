package cmd

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const vinA, vinB, gps, provider = "TESTSAMESFX0A7K9W", "TESTSAMESFX0B7K9W", "48.137154", "Example Battery Test"

const fromFlag = "--from"

func seedData(t *testing.T, dir string) (string, string) {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/snapshot.txt")
	if err != nil {
		t.Fatal(err)
	}
	input := string(raw) + "\n[GPS] Latitude: " + gps + "\n"
	r, err := battery.Analyze([]string{input})
	if err != nil {
		t.Fatal(err)
	}
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	ids := make([]string, 0, 2)
	workshop := battery.IndependentTest{Date: "2026-05-01", Provider: provider}
	for _, vin := range []string{vinA, vinB} {
		v, _ := store.VehicleFor(vin)
		id, err := db.Save(t.Context(), v, time.Now().Add(-48*time.Hour), r, p, []string{input}, "")
		if err != nil {
			t.Fatal(err)
		}
		oldEntries(t, dir, v, p.Variant, workshop)
		ids = append(ids, id)
	}
	return ids[0], ids[1]
}

// oldEntries writes a remembered profile and a battery test to a VIN history past the store, because only an earlier
// version could do it.
func oldEntries(t *testing.T, dir string, v store.Vehicle, ref battery.Ref, test battery.IndependentTest) {
	t.Helper()
	data, err := json.Marshal(test)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "packtrace.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	id := strings.Repeat("0", 32) + v.Key[:16] // like the random ID of a test
	_, failed := db.ExecContext(t.Context(), "INSERT INTO profile_preferences VALUES(?,NULL,?,?,1)", v.Key, ref.ID,
		ref.Version)
	_, err = db.ExecContext(t.Context(), "INSERT INTO independent_tests VALUES(?,NULL,?,1,1,?)", id, v.Key,
		string(data))
	if err = errors.Join(err, failed); err != nil {
		t.Fatal(err)
	}
}

func inputsKept(t *testing.T, dir, vin, id string) bool {
	t.Helper()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	v, _ := store.VehicleFor(vin)
	_, _, err = db.Get(t.Context(), v, id, true)
	if err != nil && !errors.Is(err, store.ErrExpired) {
		t.Fatal(err)
	}
	return err == nil
}

type step struct {
	line string
	code int
	want string
}

func TestOperatorCommands(t *testing.T) {
	dir := t.TempDir()
	idA, idB := seedData(t, dir)
	backupFile := filepath.Join(t.TempDir(), "backup.db")
	expand := strings.NewReplacer("{a}", vinA, "{b}", vinB, "{ida}", idA, "{idb}", idB,
		"{upper}", strings.ToUpper(idA), "{file}", backupFile)
	var log bytes.Buffer
	steps := []step{
		{"stats", 0, "Public reports      0        0\n" +
			"VIN histories       2        2\nDeleted accounts    0        0\n\nAccounts: 0\n"},
		{"delete --vin {b} --scope preference", 0, "Dry run: would forget the remembered profile skoda-enyaq-77@3"},
		{"delete --vin {b} --scope preference --yes", 0, "Forgot"},
		{"delete --vin {b} --scope preference --yes", 1, "no remembered profile"},
		{"delete --vin {a}", 0, idA},
		{"delete --vin {a}", 0, "Entered battery tests: 1"},
		{"delete --vin {b} --scope tests", 0, "Dry run: would delete 1 entered battery tests"},
		{"delete --vin {b} --scope tests --yes", 0, "Deleted 1 entered battery tests"},
		{"delete --vin {b} --scope tests --yes", 1, "no entered battery tests"},
		{"delete --vin {a} --report {idb} --yes", 1, "not found"},
		{"delete --vin {a} --report {upper} --yes", 1, "for this vehicle"},
		{"delete --vin {a} --report other --yes", 1, "for this vehicle"},
		{"delete --vin {a} --report {ida} --scope sources", 0, "Dry run"},
		{"retention --older-than 1d", 0, "Dry run: 2 reports"},
		{"backup --out {file}", 0, "verified: schema 14, 2 reports, 1 entered battery tests"},
		{"backup --out {file}", 1, "failed"},
		{"restore --from {file}", 0, "Dry run"},
		{"delete --vin {a} --report {ida} --scope sources --yes", 0, "Removed"},
		{"restore --from {file} --yes", 0, "Restored"},
		{"retention --older-than 36h --yes", 0, "2 reports"},
		{"delete --vin {b} --report {idb} --yes", 0, "Deleted"},
	}
	for _, s := range steps {
		args := strings.Fields(expand.Replace(s.line))
		var out bytes.Buffer
		got := commands[args[0]](append([]string{dataFlag, dir}, args[1:]...), &out, &out)
		log.Write(out.Bytes())
		if got != s.code || !strings.Contains(out.String(), s.want) {
			t.Fatalf("%s: %d %q", s.line, got, out.String())
		}
		if s.code == 1 && args[0] == "delete" && !inputsKept(t, dir, vinB, idB) {
			t.Fatal("deleted across VINs with the same suffix")
		}
	}
	if inputsKept(t, dir, vinA, idA) {
		t.Fatal("retention kept inputs")
	}
	for _, secret := range []string{vinA, vinB, gps, provider, "Latitude", "7K9W"} {
		if strings.Contains(log.String(), secret) {
			t.Errorf("operator output contains %q", secret)
		}
	}
}

func TestOperatorUsage(t *testing.T) {
	dir := t.TempDir()
	for _, line := range []string{"stats x", "retention", "retention --older-than soon", "retention --older-than -1d",
		"backup", "restore", "delete", "delete --vin bad", "delete --scope preference --report x --vin " + vinA,
		"delete --scope tests --report x --vin " + vinA,
		"delete --vin " + vinA + " --report x --scope all",
		"retention --bogus"} {
		args := strings.Fields(line)
		var out bytes.Buffer
		if commands[args[0]](append([]string{dataFlag, dir}, args[1:]...), &out, &out) != 2 {
			t.Errorf("accepted %v", args)
		}
	}
	var out bytes.Buffer
	if commands["stats"]([]string{dataFlag, "/dev/null/x"}, &out, &out) != 1 {
		t.Error("unusable data directory accepted")
	}
	seedData(t, dir)
	if Run([]string{"stats", dataFlag, dir}) != 0 {
		t.Error("stats not dispatched")
	}
}

// A wrong --data must not look like an empty history or a good backup.
func TestCommandsNeedAnExistingDatabase(t *testing.T) {
	file := filepath.Join(t.TempDir(), "backup.db")
	for _, line := range []string{statsName, "admin-code", "retention --older-than 2d", "retention --older-than 2d --yes",
		"backup --out " + file, "delete --vin " + vinA, "delete --vin " + vinA + " --scope tests --yes"} {
		for _, dir := range []string{t.TempDir(), filepath.Join(t.TempDir(), "missing")} {
			args := strings.Fields(line)
			var out, errw bytes.Buffer
			code := commands[args[0]](append(args[1:], dataFlag, dir), &out, &errw)
			if code != 1 || out.Len() != 0 || !strings.Contains(errw.String(), dir) ||
				!strings.Contains(errw.String(), dataFlag) {
				t.Errorf("%s: %d %q %q", line, code, out.String(), errw.String())
			}
			if entries, err := os.ReadDir(dir); len(entries) != 0 || err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s: created %v %v", line, entries, err)
			}
		}
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Error("wrote a backup of nothing", err)
	}
}

func TestRestoreCreatesADatabase(t *testing.T) {
	from, to := t.TempDir(), filepath.Join(t.TempDir(), "new", "deeper")
	id, _ := seedData(t, from)
	if code, out := ran("restore --yes --from", backupOf(t, from), dataFlag, to); code != 0 {
		t.Fatal(out)
	}
	if !inputsKept(t, to, vinA, id) {
		t.Error("the restored database lacks the report")
	}
}

func TestRejectedBackupCreatesNoDatabase(t *testing.T) {
	parent := t.TempDir()
	junk, empty := filepath.Join(parent, "junk.db"), filepath.Join(parent, "empty")
	if err := errors.Join(os.WriteFile(junk, []byte("no backup"), 0600), os.Mkdir(empty, 0700)); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{empty, filepath.Join(parent, "new"), filepath.Join(parent, "new", "deeper", "data")} {
		if code, out := ran("restore --yes --from", junk, dataFlag, dir); code != 1 {
			t.Error(dir, code, out)
		}
		if code, out := ran(statsName, dataFlag, dir); code != 1 || !strings.Contains(out, "there is no database") {
			t.Error("a rejected backup left a database", dir, code, out)
		}
	}
	for dir, want := range map[string]int{parent: 2, empty: 0} {
		if left, err := os.ReadDir(dir); err != nil || len(left) != want {
			t.Error("a rejected backup left files or directories", dir, left, err)
		}
	}
}

// unusable has databases that this version cannot open, by the way to make them.
var unusable = map[string]func(file string) error{
	"damaged header": func(file string) error { return overwrite(file, 0, make([]byte, 200)) },
	"truncated":      func(file string) error { return os.Truncate(file, 5000) },
	"newer schema":   func(file string) error { return overwrite(file, 60, []byte{0, 0, 0, 99}) }, // user_version
}

func overwrite(file string, at int64, data []byte) error {
	f, err := os.OpenFile(file, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(data, at)
	return errors.Join(err, f.Close())
}

func content(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func ran(line string, more ...string) (int, string) {
	args := append(strings.Fields(line), more...)
	var out bytes.Buffer
	return commands[args[0]](args[1:], &out, &out), out.String()
}

func backupOf(t *testing.T, dir string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "saved.db")
	if code, out := ran("backup --out", file, dataFlag, dir); code != 0 {
		t.Fatal(out)
	}
	return file
}

func TestRestoreReplacesADatabaseThatCannotBeOpened(t *testing.T) {
	good := t.TempDir()
	id, _ := seedData(t, good)
	backupFile, junk := backupOf(t, good), filepath.Join(t.TempDir(), "junk.db")
	if err := os.WriteFile(junk, []byte("no backup"), 0600); err != nil {
		t.Fatal(err)
	}
	for name, spoil := range unusable {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			seedData(t, dir)
			file := filepath.Join(dir, "packtrace.db")
			if err := spoil(file); err != nil {
				t.Fatal(err)
			}
			before := content(t, file)
			if code, out := ran("restore --yes", dataFlag, dir, fromFlag, junk); code != 1 || content(t, file) != before {
				t.Error("a refused backup changed the database", out)
			}
			code, out := ran("restore --yes", dataFlag, dir, fromFlag, backupFile)
			if code != 0 || !strings.Contains(out, "Restored and verified") || !inputsKept(t, dir, vinA, id) {
				t.Fatal(code, out)
			}
			kept, err := filepath.Glob(filepath.Join(dir, "unreadable-*", "packtrace.db"))
			if err != nil || len(kept) != 1 || !strings.Contains(out, kept[0]) {
				t.Fatal("the message must name the former database", kept, out, err)
			}
			if content(t, kept[0]) != before {
				t.Error("the former database changed")
			}
		})
	}
}

// Only a file that this version cannot read moves away. A lock or old data needs an action of the operator.
func TestRestoreMovesNoReadableDatabase(t *testing.T) {
	good, old := t.TempDir(), withOldReport(t)
	seedData(t, good)
	backupFile := backupOf(t, good)
	if code, out := ran("restore --yes", dataFlag, old, fromFlag, backupFile); code != 1 ||
		!strings.Contains(out, store.ErrOldData.Error()) {
		t.Error(code, out)
	}
	db, err := sql.Open("sqlite", filepath.Join(good, "packtrace.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	if code, out := ran("restore --yes", dataFlag, good, fromFlag, backupFile); code != 1 ||
		!strings.Contains(out, "locked") {
		t.Error(code, out)
	}
	for _, dir := range []string{good, old} {
		if moved, _ := filepath.Glob(filepath.Join(dir, "unreadable-*")); len(moved) != 0 {
			t.Error("moved", moved)
		}
	}
}

func TestRetentionRejectsUnsafeAges(t *testing.T) {
	dir := t.TempDir()
	idA, idB := seedData(t, dir)
	for _, age := range []string{"213504d", "106752d", "9223372036854775807d", "9223372036854775808d", "0d", "-1d",
		"-213504d", "-48h", "0h", "9999999999h"} {
		var out, errw bytes.Buffer
		if code := retention([]string{"--data", dir, "--yes", "--older-than", age}, &out, &errw); code != 2 {
			t.Errorf("%s: exit %d %s", age, code, out.String())
		}
	}
	if !inputsKept(t, dir, vinA, idA) || !inputsKept(t, dir, vinB, idB) {
		t.Fatal("a rejected age removed original inputs")
	}
}
