package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

func openLite(t *testing.T, dir string) *Store {
	t.Helper()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// pairWithBOM is a paired upload with a byte order mark and CRLF line ends.
func pairWithBOM(t *testing.T) []string {
	t.Helper()
	out := make([]string, 0, 2)
	for _, name := range []string{"start.txt", "end.txt"} {
		raw, err := os.ReadFile("../../testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n", "\r\n")
		out = append(out, "\ufeff"+strings.TrimPrefix(text, "\ufeff"))
	}
	return out
}

// fullData fills dir with two vehicles that share a suffix, a paired upload, a report without its inputs, an account
// with a report and at least one row in every table.
func fullData(t *testing.T, dir string) {
	t.Helper()
	ctx, now := t.Context(), time.Now()
	a, b := vehicles(t)
	db := openLite(t, dir)
	single := seed(t, db, a, now)
	raw := pairWithBOM(t)
	r, err := battery.Analyze(raw)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := db.Save(ctx, b, now, r, assumed(t), raw, `Größe "x"\ 🔋`)
	if err != nil {
		t.Fatal(err)
	}
	snap, gone := seed(t, db, b, now.Add(-time.Hour)), seed(t, db, b, now.Add(-2*time.Hour))
	if _, err = db.Remove(ctx, b, gone, ScopeSources, true); err != nil {
		t.Fatal(err)
	}
	token := session(t, db, b)
	entry := workshop("2026-05-01")
	entry.Health, entry.Net = new(90.1), battery.Pair{Current: new(69.7), New: new(77.00000000000001)}
	enter(t, db, b, entry)
	correct(t, db, b, snap, correctedDay)
	exact := Bounds{battery.Algorithm, math.SmallestNonzeroFloat64, 900.1000000000001}
	if err = errors.Join(db.Confirm(ctx, token, b, now, pair, exact),
		db.SetDashboard(ctx, token, b, now, pair, exact, battery.Dashboard{Start: 99.9, End: 0.1}),
		db.Confirm(ctx, session(t, db, a), a, now, single, Bounds{"y", -1.5, math.MaxFloat64}),
		db.Remember(ctx, token, b, now, assumed(t).Variant)); err != nil {
		t.Fatal(err)
	}
	accountWithReport(t, db.db.pool, "first", a)
	if _, err = db.IssueSetupCode(ctx, a, now); err != nil {
		t.Fatal(err)
	}
	put(t, db.db.pool, "INSERT INTO credentials VALUES(?,?)", a.Key, HashPassword("synthetic passphrase 1"))
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
}

// view has everything that a user can read of a vehicle, and a new analysis of each stored upload.
func view(t *testing.T, db *Store, v Vehicle) []any {
	t.Helper()
	ctx := t.Context()
	list, total, err := db.Past(ctx, v, 100)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := db.Credential(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := db.Preference(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	tests, err := db.Tests(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	out := []any{list, total, hash, ref, tests}
	for _, p := range list {
		_, raw, err := db.Get(ctx, v, p.ID, true)
		if err != nil {
			out = append(out, err.Error())
			continue
		}
		again, err := battery.Shipped.Analyze(raw, p.Profile)
		out = append(out, raw, again, err != nil)
	}
	return out
}

func fileSum(t *testing.T, dir string) [sha256.Size]byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, databaseFile))
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(data)
}

func wantCopied(t *testing.T, c Copy, copied, present bool) {
	t.Helper()
	if len(c.Tables) != len(copiedTables) {
		t.Fatal(c.Tables)
	}
	for _, table := range c.Tables {
		want := CopiedTable{Name: table.Name, Source: table.Source, Bytes: table.Bytes, Digest: table.Digest}
		if copied {
			want.Copied = table.Source
		}
		if present {
			want.Present = table.Source
		}
		binary := table.Name == reportTable || table.Name == summaryTable
		if table != want || table.Source == 0 || len(table.Digest) != 64 || binary != (table.Bytes > 0) {
			t.Errorf("%+v", table)
		}
	}
}

func TestCopyIsExactAndRepeatable(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	dsn := postgresOnly(t, dir)
	fullData(t, dir)
	before := fileSum(t, dir)
	dry, err := CopyToPostgres(ctx, dir, dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	wantCopied(t, dry, true, false)
	db, err := connectPostgres(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if left := lines(t, db, "SELECT tablename FROM pg_tables WHERE schemaname=current_schema()"); len(left) != 0 {
		t.Fatal("the dry run left tables", left)
	}
	_ = db.Close()
	done, err := CopyToPostgres(ctx, dir, dsn, true)
	if err != nil || !reflect.DeepEqual(done.Tables, dry.Tables) {
		t.Fatal(done, err)
	}
	for _, apply := range []bool{false, true} {
		again, err := CopyToPostgres(ctx, dir, dsn, apply)
		if err != nil {
			t.Fatal(err)
		}
		wantCopied(t, again, false, true)
	}
	if fileSum(t, dir) != before {
		t.Error("the copy changed the source")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "restore-*")); len(left) != 0 {
		t.Error("private files left behind", left)
	}
	target, source := openDB(t, dir), openLite(t, dir)
	for _, table := range grantTables {
		if rowCount(t, target, table) != 0 || rowCount(t, source, table) == 0 {
			t.Error("copied", table)
		}
	}
	a, b := vehicles(t)
	for _, v := range []Vehicle{a, b} {
		if got, want := view(t, target, v), view(t, source, v); !reflect.DeepEqual(got, want) {
			t.Errorf("got\n%+v\nwant\n%+v", got, want)
		}
	}
}

func TestInterruptedCopyLeavesNothing(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	dsn := postgresOnly(t, dir)
	fullData(t, dir)
	target := openDB(t, dir)
	free := trap(t, target, "BEFORE INSERT", "captures")
	if _, err := CopyToPostgres(ctx, dir, dsn, true); err == nil || errors.Is(err, ErrConflict) {
		t.Fatal("a failed insert must stop the copy", err)
	}
	for _, table := range copiedTables {
		if n := rowCount(t, target, table.name); n != 0 {
			t.Error("the interrupted copy left rows in", table.name, n)
		}
	}
	free()
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := CopyToPostgres(ended, dir, dsn, true); err == nil {
		t.Fatal("copied after an interruption")
	}
	c, err := CopyToPostgres(ctx, dir, dsn, true)
	if err != nil {
		t.Fatal(err)
	}
	wantCopied(t, c, true, false)
	if n := rowCount(t, target, "reports"); n != 5 {
		t.Error("reports", n)
	}
}

func TestCopyRefusesOtherData(t *testing.T) {
	for name, change := range map[string]string{
		"changed": "UPDATE reports SET name='Renamed' WHERE id=(SELECT id FROM reports ORDER BY id LIMIT 1)",
		"missing": "DELETE FROM independent_tests",
		"more":    "INSERT INTO credentials VALUES('another vehicle','hash')",
	} {
		t.Run(name, func(t *testing.T) {
			ctx, dir := t.Context(), t.TempDir()
			dsn := postgresOnly(t, dir)
			fullData(t, dir)
			if _, err := CopyToPostgres(ctx, dir, dsn, true); err != nil {
				t.Fatal(err)
			}
			target := openDB(t, dir)
			if _, err := target.db.pool.ExecContext(ctx, change); err != nil {
				t.Fatal(err)
			}
			state := func() []string {
				return lines(t, target.db, `SELECT r::text FROM reports r UNION ALL SELECT c::text FROM credentials c
UNION ALL SELECT i::text FROM independent_tests i`)
			}
			before := state()
			for _, apply := range []bool{false, true} {
				if _, err := CopyToPostgres(ctx, dir, dsn, apply); !errors.Is(err, ErrConflict) {
					t.Error("no conflict", err)
				}
			}
			if !slices.Equal(state(), before) {
				t.Error("the refused copy changed the target")
			}
		})
	}
}

// The date that a user entered belongs to one report of one vehicle, also after the copy.
func TestCopiedCaptureDates(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	dsn := postgresOnly(t, dir)
	const otherDay = "2024-02-29"
	a, b := vehicles(t)
	source := openLite(t, dir)
	idA, idB, plain := seed(t, source, a, time.Now()), seed(t, source, b, time.Now()), seed(t, source, b, time.Now())
	correct(t, source, a, idA, correctedDay)
	correct(t, source, b, idB, otherDay)
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := CopyToPostgres(ctx, dir, dsn, true); err != nil {
		t.Fatal(err)
	}
	target := openDB(t, dir)
	wantCorrected(t, target, a, idA, correctedDay)
	wantCorrected(t, target, b, idB, otherDay)
	wantCorrected(t, target, b, plain, "")
	if _, _, err := target.Get(ctx, a, idB, false); err == nil {
		t.Error("read across vehicles with the same suffix")
	}
	before := stored(t, target, idB)
	for _, change := range []string{"captured='2023-01-01'", "report='" + plain + "'", "captured='" + otherDay + "'"} {
		if _, err := execute(t, target, "UPDATE captures SET "+change+" WHERE captured<>'"+correctedDay+"'"); err != nil {
			t.Fatal(err)
		}
		if _, err := CopyToPostgres(ctx, dir, dsn, true); !errors.Is(err, ErrConflict) {
			t.Error("no conflict", change, err)
		}
	}
	if _, err := execute(t, target, "UPDATE captures SET report='"+idB+"' WHERE captured='"+otherDay+"'"); err != nil {
		t.Fatal(err)
	}
	if _, err := CopyToPostgres(ctx, dir, dsn, true); err != nil {
		t.Error("equal data again", err)
	}
	if _, err := target.Remove(ctx, a, idA, ScopeSources, true); err != nil {
		t.Fatal(err)
	}
	wantCorrected(t, target, a, idA, correctedDay)
	if !slices.EqualFunc(before, stored(t, target, idB), bytes.Equal) {
		t.Error("the original report changed")
	}
	if _, err := target.Remove(ctx, a, idA, ScopeReport, true); err != nil || rowCount(t, target, "captures") != 1 {
		t.Error("the date outlived its report", err)
	}
	if _, _, err := target.Expire(ctx, time.Now().Add(time.Hour), true); err != nil {
		t.Fatal(err)
	}
	wantCorrected(t, target, b, idB, otherDay)
}

func TestCopyUpgradesItsOwnFile(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	dsn := postgresOnly(t, dir)
	a, _ := vehicles(t)
	hash := oldSchema(t, dir, 2, a)
	before := fileSum(t, dir)
	if c, err := CopyToPostgres(ctx, dir, dsn, true); err != nil || c.Summary.Version != 2 {
		t.Fatal(c, err)
	}
	if fileSum(t, dir) != before {
		t.Error("the copy upgraded the source")
	}
	if got, err := openDB(t, dir).Credential(ctx, a); err != nil || got != hash {
		t.Error("password lost", err)
	}
}

// Only the connections of the store enforce the references. Another tool can leave rows without a report.
func TestCopyNamesRowsWithoutAReport(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	dsn := postgresOnly(t, dir)
	fullData(t, dir)
	edit(t, filepath.Join(dir, databaseFile), "INSERT INTO confirmations VALUES('gone','x',1,2,NULL,3)")
	if _, err := CopyToPostgres(ctx, dir, dsn, true); err == nil || !strings.Contains(err.Error(), "confirmations") {
		t.Fatal(err)
	}
}

func TestCopyNoticesAChangedSource(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	db := openLite(t, dir)
	a, _ := vehicles(t)
	seed(t, db, a, time.Now())
	unchanged, stop, err := watch(ctx, filepath.Join(dir, databaseFile))
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if err = unchanged(); err != nil {
		t.Fatal(err)
	}
	seed(t, db, a, time.Now())
	if unchanged() == nil {
		t.Error("missed a write of the running server")
	}
}

// A new table must be copied, or it belongs to the list of tables that must never be copied.
func TestCopyKnowsEveryTable(t *testing.T) {
	db := openLite(t, t.TempDir())
	known := slices.Grow(slices.Clone(grantTables), len(copiedTables))
	for _, table := range copiedTables {
		known = append(known, table.name)
		var keys int
		if err := db.db.QueryRowContext(t.Context(), "SELECT max(pk) FROM pragma_table_info(?) WHERE pk=cid+1",
			table.name).Scan(&keys); err != nil || keys != table.keys {
			t.Error(table.name, "must start with its key columns", keys, err)
		}
	}
	slices.Sort(known)
	if got := lines(t, db.db, "SELECT name FROM sqlite_master WHERE type='table'"); !slices.Equal(got, known) {
		t.Error(got, "want", known)
	}
}

func TestCopyNeedsASource(t *testing.T) {
	dir := t.TempDir()
	if _, err := CopyToPostgres(t.Context(), dir, "postgres://x@127.0.0.1:1/x?sslmode=disable", true); err == nil {
		t.Fatal("copied nothing")
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Error("created a source", left)
	}
}
