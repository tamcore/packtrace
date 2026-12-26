package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/tamcore/packtrace/internal/pgtest"
	"modernc.org/sqlite"
)

const oldCode, oldToken = "AAAA-BBBB-CCCC-DDDD", "live"

func put(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(query, err)
	}
}

func openRaw(t *testing.T, dir string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, databaseFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// grantOld gives a the access of an older schema: a session and, since version 2, a password and an unused code.
func grantOld(t *testing.T, db *sql.DB, version int, a Vehicle) {
	t.Helper()
	if version >= onlyAccountsSchema {
		return
	}
	soon := time.Now().Add(time.Hour).Unix()
	put(t, db, "INSERT INTO sessions(digest,vehicle,suffix,expires) VALUES(?,?,?,?)", digest(oldToken), a.Key, a.Suffix,
		soon)
	if version < 2 {
		return
	}
	put(t, db, "INSERT INTO credentials VALUES(?,?)", a.Key, HashPassword("synthetic passphrase 1"))
	put(t, db, "INSERT INTO setup_codes VALUES(?,?,?)", a.Key, codeDigest(oldCode), soon)
}

// oldSchema writes a SQLite database of an older version without reports.
func oldSchema(t *testing.T, dir string, version int, a Vehicle) {
	t.Helper()
	db := openRaw(t, dir)
	put(t, db, "PRAGMA journal_mode=WAL")
	for _, m := range migrations[:version] {
		put(t, db, m)
	}
	grantOld(t, db, version, a)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// previous returns a database of the last schema before accounts, without reports.
func previous(t *testing.T, dir string, a Vehicle) *sql.DB { return before(t, dir, accountSchema, a) }

// before returns a database of the last schema before version, with the former access to a.
func before(t *testing.T, dir string, version int, a Vehicle) *sql.DB {
	t.Helper()
	dsn := pgtest.DSN(t, dir)
	if dsn == "" {
		oldSchema(t, dir, version-1, a)
		return openRaw(t, dir)
	}
	db, err := connectPostgres(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, m := range pgMigrations[:version-pgFirst] {
		put(t, db, m, pgx.QueryExecModeSimpleProtocol)
	}
	grantOld(t, db, version-1, a)
	return db
}

func onLite(db *sql.DB) bool {
	_, ok := db.Driver().(*sqlite.Driver)
	return ok
}

// state describes the schema, its version and all rows.
func state(t *testing.T, db *sql.DB) []string {
	t.Helper()
	tables, out := "SELECT name FROM sqlite_master WHERE type='table'", []string(nil)
	if onLite(db) {
		out = append(lines(t, db, "SELECT name||coalesce(sql,'') FROM sqlite_master"),
			lines(t, db, "SELECT 'version '||user_version FROM pragma_user_version")...)
	} else {
		tables = "SELECT tablename FROM pg_tables WHERE schemaname=current_schema()"
		out = append(lines(t, db, "SELECT indexdef FROM pg_indexes WHERE schemaname=current_schema()"),
			lines(t, db, `SELECT table_name||' '||column_name||' '||data_type FROM information_schema.columns
WHERE table_schema=current_schema()`)...)
	}
	for _, table := range lines(t, db, tables) {
		out = append(out, dump(t, db, table)...)
	}
	return out
}

func dump(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), "SELECT * FROM "+table)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		row, err := values(rows, len(columns))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, table+fmt.Sprint(row))
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func wantState(t *testing.T, db *sql.DB, want []string) {
	t.Helper()
	if got := state(t, db); !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// onlyAccountsSchema drops formerTables, which gave access by VIN.
const onlyAccountsSchema = 13

var formerTables = []string{"credentials", "sessions", "setup_codes"}

func tablesOf(t *testing.T, db *sql.DB) []string {
	t.Helper()
	if onLite(db) {
		return lines(t, db, "SELECT name FROM sqlite_master WHERE type='table' ORDER BY name")
	}
	return lines(t, db, `SELECT tablename::text COLLATE "C" FROM pg_tables WHERE schemaname=current_schema() ORDER BY 1`)
}

func wantNoOldAccess(t *testing.T, db *Store) {
	t.Helper()
	for _, table := range tablesOf(t, db.db.pool) {
		if slices.Contains(formerTables, table) {
			t.Error("the upgrade left the table", table)
		}
	}
	if _, err := db.SignedIn(t.Context(), oldToken, time.Now()); !errors.Is(err, sql.ErrNoRows) {
		t.Error("a former session is still valid", err)
	}
}

func TestUpgradeEndsTheFormerAccess(t *testing.T) {
	dir := t.TempDir()
	a, _ := vehicles(t)
	previous(t, dir, a)
	db := openDB(t, dir)
	wantNoOldAccess(t, db)
	if id := seed(t, db, a, time.Now()); !hasInputs(t, db, a, id) {
		t.Error("the upgraded database stores no report")
	}
}

func without(list []string, name string) []string {
	return slices.DeleteFunc(list, func(s string) bool { return s == name })
}

// Reports, entries and accounts stay as they are, and only the former access goes.
func TestUpgradeDropsOnlyTheFormerAccess(t *testing.T) {
	dir := t.TempDir()
	a, _ := vehicles(t)
	raw := before(t, dir, onlyAccountsSchema, a)
	o := accountWithReport(t, raw, "first", a)
	old := newReportID()
	put(t, raw, `INSERT INTO reports SELECT ?,NULL,?,created,result,engine,first_export,second_export,name,
inputs_expired,profile FROM reports WHERE id=?`, old, a.Key, o.report)
	put(t, raw, "INSERT INTO summaries SELECT ?,engine,profile,data,intervals FROM summaries WHERE report=?", old,
		o.report)
	kept := slices.DeleteFunc(tablesOf(t, raw), func(s string) bool { return slices.Contains(formerTables, s) })
	rows := func(from *sql.DB) (out []string) { // PostgreSQL refuses an old statement after the change of a table
		for _, table := range kept {
			if table != "schema_version" {
				for _, row := range dump(t, from, table) {
					if table == accountTable { // the upgrade adds an empty handle
						row = strings.Replace(row, " <nil>]", "]", 1)
					}
					out = append(out, row)
				}
			}
		}
		return out
	}
	want := rows(raw)
	db := openDB(t, dir)
	wantNoOldAccess(t, db)
	if got := rows(db.db.pool); !slices.Equal(got, want) || !slices.Equal(without(tablesOf(t, raw), passkeyTable), kept) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for v, id := range map[Vehicle]string{a: old, {Key: o.vehicle, Owner: o.account, Suffix: a.Suffix}: o.report} {
		if _, _, err := db.Get(t.Context(), v, id, true); err != nil {
			t.Error("lost a report", err)
		}
	}
	upgraded := state(t, db.db.pool)
	openDB(t, dir)
	wantState(t, db.db.pool, upgraded)
}

func TestEveryOldVersionWithoutReportsWorks(t *testing.T) {
	sqliteOnly(t)
	a, _ := vehicles(t)
	for version := 1; version < accountSchema; version++ {
		dir, scratch := t.TempDir(), t.TempDir()
		oldSchema(t, dir, version, a)
		file := filepath.Join(dir, databaseFile)
		if sum, err := Verify(t.Context(), file, scratch); err != nil || sum != (Summary{Version: version}) {
			t.Fatal(version, sum, err)
		}
		if left, _ := os.ReadDir(scratch); len(left) != 0 {
			t.Fatal("trial copy left behind", left)
		}
		restored, _ := live(t)
		if _, err := restored.Restore(t.Context(), file); err != nil {
			t.Fatal(version, err)
		}
		wantNoOldAccess(t, restored)
		wantNoOldAccess(t, openDB(t, dir))
	}
}

const oldReport = "INSERT INTO reports(id,vehicle,created,result,engine,first_export) VALUES('old','v',1,?,'test',?)"

// oldRows has a row for each table that schema 11 replaces.
var oldRows = map[string]string{
	"confirmations":       "INSERT INTO confirmations VALUES('old','x',1,2,3)",
	"dashboards":          "INSERT INTO dashboards VALUES('old','x',1,2,90,10,3)",
	"captures":            "INSERT INTO captures VALUES('old','2025-01-01',3)",
	"profile_preferences": "INSERT INTO profile_preferences VALUES('v','x',1,1)",
	"independent_tests":   "INSERT INTO independent_tests VALUES('x','v',1,1,'{}')",
	reportTable:           "",
}

func TestOldDataIsRefusedWithoutAChange(t *testing.T) {
	a, _ := vehicles(t)
	for _, table := range replacedTables {
		t.Run(table, func(t *testing.T) {
			dir := t.TempDir()
			raw := previous(t, dir, a)
			row, known := oldRows[table]
			if !known {
				t.Fatal("no row for this table")
			}
			// PostgreSQL refuses a child without a report, so only SQLite tests the child alone.
			if row == "" || !onLite(raw) {
				put(t, raw, oldReport, []byte(`{"Kind":"Snapshot"}`), []byte("old"))
			}
			if row != "" {
				put(t, raw, row)
			}
			before := state(t, raw)
			for range 2 {
				_, err := openBackend(t, dir)
				if !errors.Is(err, ErrOldData) {
					t.Fatal("accepted old data", err)
				}
				wantState(t, raw, before)
			}
			for _, text := range []string{"previous release", "backup", "keep the old database", "new data directory",
				"PostgreSQL schema", "docs/operations.md", "Nothing was changed"} {
				if !strings.Contains(ErrOldData.Error(), text) {
					t.Error("the message lacks", text)
				}
			}
			for _, left := range slices.Backward(replacedTables) {
				put(t, raw, "DELETE FROM "+left)
			}
			if db, err := openBackend(t, dir); err != nil || db.Close() != nil {
				t.Error("refused an empty database", err)
			}
		})
	}
}

func TestOldBackupIsRefusedWithoutAChange(t *testing.T) {
	sqliteOnly(t)
	a, _ := vehicles(t)
	for version := 1; version < accountSchema; version++ {
		dir := t.TempDir()
		oldSchema(t, dir, version, a)
		raw := openRaw(t, dir)
		put(t, raw, oldReport, []byte(`{"Kind":"Snapshot"}`), []byte("old"))
		before, file := state(t, raw), filepath.Join(dir, databaseFile)
		target, intact := live(t)
		_, open := Open(dir)
		_, verify := Verify(t.Context(), file, t.TempDir())
		_, restore := target.Restore(t.Context(), file)
		for name, err := range map[string]error{"open": open, "verify": verify, "restore": restore} {
			if !errors.Is(err, ErrOldData) {
				t.Errorf("schema %d, %s: %v", version, name, err)
			}
		}
		intact()
		wantState(t, raw, before)
	}
}

func TestOldDataIsNotCopied(t *testing.T) {
	dir := t.TempDir()
	dsn := postgresOnly(t, dir)
	a, _ := vehicles(t)
	oldSchema(t, dir, accountSchema-1, a)
	raw := openRaw(t, dir)
	put(t, raw, oldReport, []byte(`{"Kind":"Snapshot"}`), []byte("old"))
	before := state(t, raw)
	if _, err := CopyToPostgres(t.Context(), dir, dsn, true); !errors.Is(err, ErrOldData) {
		t.Fatal(err)
	}
	wantState(t, raw, before)
	target := previous(t, dir, a)
	put(t, target, oldReport, []byte(`{"Kind":"Snapshot"}`), []byte("old"))
	before = state(t, target)
	full := t.TempDir()
	fullData(t, full)
	if _, err := CopyToPostgres(t.Context(), full, dsn, true); !errors.Is(err, ErrOldData) {
		t.Fatal("replaced old data in the target", err)
	}
	wantState(t, target, before)
}
