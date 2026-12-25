package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/pgtest"
)

// owned names the rows that accountWithReport writes.
type owned struct{ account, vehicle, report string }

// accountWithReport writes past the store, which has no accounts yet, one row into every table with an owner.
func accountWithReport(t *testing.T, db *sql.DB, login string, v Vehicle) owned {
	t.Helper()
	o := owned{newReportID(), randomID(), newReportID()}
	profile, err := encodeProfile(assumed(t))
	if err != nil {
		t.Fatal(err)
	}
	result, err := json.Marshal(battery.Report{Kind: kindRecording})
	if err != nil {
		t.Fatal(err)
	}
	test, err := encodeTest(workshop("2026-05-04"))
	if err != nil {
		t.Fatal(err)
	}
	put(t, db, "INSERT INTO accounts VALUES(?,?,'user','',1,1)", o.account, login)
	put(t, db, "INSERT INTO account_codes VALUES(?,?,1)", o.account, digest(login))
	put(t, db, "INSERT INTO account_sessions VALUES(?,?,1)", digest(login), o.account)
	put(t, db, "INSERT INTO vehicles VALUES(?,?,?,?,1,NULL,1)", o.vehicle, o.account, v.Key, v.Suffix)
	put(t, db, "INSERT INTO reports VALUES(?,?,?,1,?,'test',?,NULL,NULL,NULL,?)", o.report, o.account, o.vehicle, result,
		[]byte("a"), profile)
	put(t, db, "INSERT INTO summaries VALUES(?,'test',?,?,?)", o.report, profile, result, []byte("null"))
	put(t, db, "INSERT INTO confirmations VALUES(?,'x',1,2,?,1)", o.report, o.account)
	put(t, db, "INSERT INTO dashboards VALUES(?,'x',1,2,?,90,10,1)", o.report, o.account)
	put(t, db, "INSERT INTO captures VALUES(?,?,'2025-01-01',1)", o.report, o.account)
	put(t, db, "INSERT INTO profile_preferences VALUES(?,?,'x',1,1)", o.vehicle, o.account)
	put(t, db, "INSERT INTO independent_tests VALUES(?,?,?,1,1,?)", randomID(), o.account, o.vehicle, test)
	return o
}

func inOneTransaction(t *testing.T, db *sql.DB, statements ...string) error {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range statements {
		if _, err = tx.ExecContext(t.Context(), q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Both accounts have the same VIN.
func TestForeignKeysRefuseAWrongOwner(t *testing.T) {
	store := openDB(t, t.TempDir())
	db := store.db.pool
	v, _ := vehicles(t)
	a, b := accountWithReport(t, db, "first", v), accountWithReport(t, db, "second", v)
	before := state(t, db)
	fill := strings.NewReplacer("{a}", a.account, "{b}", b.account, "{va}", a.vehicle, "{vb}", b.vehicle, "{ra}", a.report,
		"{new}", newReportID())
	const report = ",created,result,engine,first_export,second_export,name,inputs_expired,profile FROM reports " +
		"WHERE id='{ra}'"
	for name, statement := range map[string]string{
		"report with the vehicle of another owner": "INSERT INTO reports SELECT '{new}','{a}','{vb}'" + report,
		"report with an unknown owner":             "INSERT INTO reports SELECT '{new}','{new}','{va}'" + report,
		"report with a VIN digest and an owner":    "INSERT INTO reports SELECT '{new}','{a}','" + v.Key + "'" + report,
		"moved report":                             "UPDATE reports SET owner='{b}',vehicle='{vb}' WHERE id='{ra}'",
		"confirmation":                             "UPDATE confirmations SET owner='{b}' WHERE report='{ra}'",
		"reading":                                  "UPDATE dashboards SET owner='{b}' WHERE report='{ra}'",
		"capture date":                             "UPDATE captures SET owner='{b}' WHERE report='{ra}'",
		"battery test":                             "UPDATE independent_tests SET owner='{b}' WHERE vehicle='{va}'",
		"profile default":                          "UPDATE profile_preferences SET owner='{b}' WHERE vehicle='{va}'",
		"confirmation without report":              "INSERT INTO confirmations VALUES('{new}','y',1,2,NULL,1)",
		"deleted report with children":             "DELETE FROM reports WHERE id='{ra}'",
		"deleted vehicle with rows":                "DELETE FROM vehicles WHERE id='{va}'",
		"deleted account with rows": "DELETE FROM account_codes; DELETE FROM account_sessions; " +
			"DELETE FROM accounts WHERE id='{a}'",
	} {
		if err := inOneTransaction(t, db, strings.Split(fill.Replace(statement), "; ")...); err == nil {
			t.Errorf("%s: accepted", name)
		}
		wantState(t, db, before)
	}
	move := []string{"UPDATE captures SET owner='{b}' WHERE report='{ra}'",
		"UPDATE confirmations SET owner='{b}' WHERE report='{ra}'", "UPDATE dashboards SET owner='{b}' WHERE report='{ra}'",
		"UPDATE reports SET owner='{b}',vehicle='{vb}' WHERE id='{ra}'"}
	for i, q := range move {
		move[i] = fill.Replace(q)
	}
	if err := inOneTransaction(t, db, move...); err != nil {
		t.Error("a complete move must work in any order", err)
	}
}

func schemaVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	query := "SELECT version FROM schema_version"
	if onLite(db) {
		query = "PRAGMA user_version"
	}
	var n int
	if err := db.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEveryScriptRaisesTheVersionByOne(t *testing.T) {
	dir := t.TempDir()
	scripts, first := migrations, 1
	db := openRaw(t, dir)
	if dsn := pgtest.DSN(t, dir); dsn != "" {
		var err error
		if db, err = connectPostgres(t.Context(), dsn); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		scripts, first = pgMigrations, pgFirst
	}
	for i, m := range scripts {
		if onLite(db) {
			put(t, db, m)
		} else {
			put(t, db, m, pgx.QueryExecModeSimpleProtocol)
		}
		if got := schemaVersion(t, db); got != first+i {
			t.Fatalf("script %d gives version %d, want %d", i, got, first+i)
		}
	}
	if len(scripts) != len(migrations)-first+1 {
		t.Error("scripts", len(scripts))
	}
	before := state(t, db)
	openDB(t, dir)
	wantState(t, db, before)
}

func TestEveryScriptFileIsInItsList(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	name := regexp.MustCompile(`^(pg)?(\d{3})\.sql$`)
	next := map[string]int{"": 1, "pg": pgFirst}
	for _, f := range files {
		m := name.FindStringSubmatch(f.Name())
		if m == nil {
			continue
		}
		list, first := migrations, 1
		if m[1] == "pg" {
			list, first = pgMigrations, pgFirst
		}
		n, _ := strconv.Atoi(m[2])
		text, err := os.ReadFile(f.Name())
		if err != nil || n != next[m[1]] || n-first >= len(list) || list[n-first] != string(text) {
			t.Fatal(f.Name(), "has a gap before it or is not in its list", err)
		}
		next[m[1]]++
	}
	if next[""] != len(migrations)+1 || next["pg"] != len(migrations)+1 {
		t.Error("scripts without a file", next)
	}
}

func TestNewerSchemaIsRefused(t *testing.T) {
	sqliteOnly(t)
	dir := t.TempDir()
	db := openDB(t, dir)
	put(t, db.db.pool, "PRAGMA user_version=99")
	if _, err := Open(dir); err == nil {
		t.Fatal("accepted a newer schema")
	}
}

// breakScript inserts a wrong statement after a part of the new script, for both databases.
func breakScript(t *testing.T, part float64) (repair func()) {
	t.Helper()
	lite, pg := migrations[accountSchema-1], pgMigrations[accountSchema-pgFirst]
	broken := func(script string) string {
		statements := strings.SplitAfter(script, ";\n")
		at := int(part * float64(len(statements)-1))
		return strings.Join(slices.Insert(statements, at, "SELECT x FROM missing;\n"), "")
	}
	repair = func() { migrations[accountSchema-1], pgMigrations[accountSchema-pgFirst] = lite, pg }
	t.Cleanup(repair)
	migrations[accountSchema-1], pgMigrations[accountSchema-pgFirst] = broken(lite), broken(pg)
	return repair
}

func TestFailedUpgradeChangesNothing(t *testing.T) {
	a, _ := vehicles(t)
	for place, part := range map[string]float64{"start": 0, "middle": 0.5, "end": 1} {
		t.Run(place, func(t *testing.T) {
			dir := t.TempDir()
			raw, hash := previous(t, dir, a)
			before := state(t, raw)
			repair := breakScript(t, part)
			for range 2 {
				if _, err := openBackend(t, dir); err == nil {
					t.Fatal("the broken script worked")
				}
				wantState(t, raw, before)
			}
			repair()
			wantAccess(t, openDB(t, dir), a, hash)
			if n := schemaVersion(t, raw); n != len(migrations) {
				t.Error("version", n)
			}
		})
	}
}

// The process ends after the last statement of the new script, before the commit.
func TestInterruptedUpgradeChangesNothing(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	a, _ := vehicles(t)
	raw, hash := previous(t, dir, a)
	before := state(t, raw)
	tx, err := raw.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if onLite(raw) {
		if _, err = tx.ExecContext(ctx, migrations[accountSchema-1]); err != nil {
			t.Fatal(err)
		}
		dir = crashed(t, dir)
		raw = openRaw(t, dir)
	} else {
		var pid int
		if err = tx.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
			t.Fatal(err)
		}
		if err = upgradePostgres(ctx, tx); err != nil {
			t.Fatal(err)
		}
		put(t, raw, "SELECT pg_terminate_backend(?)", pid)
	}
	wantState(t, raw, before)
	wantAccess(t, openDB(t, dir), a, hash)
}

// crashed copies the files of a database as they are on the disk now.
func crashed(t *testing.T, dir string) string {
	t.Helper()
	out := t.TempDir()
	if err := os.CopyFS(out, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestUpgradesAtTheSameTimeRunOnce(t *testing.T) {
	dir := t.TempDir()
	a, _ := vehicles(t)
	raw, hash := previous(t, dir, a)
	dsn := pgtest.DSN(t, dir)
	const starts = 5
	errs := make(chan error, starts)
	for range starts {
		go func() {
			open := func(context.Context, string) (*Store, error) { return Open(dir) }
			if dsn != "" {
				open = OpenPostgres
			}
			db, err := open(t.Context(), dsn)
			if err == nil {
				err = db.Close()
			}
			errs <- err
		}()
	}
	for range starts {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if n := schemaVersion(t, raw); n != len(migrations) {
		t.Error("version", n)
	}
	wantAccess(t, openDB(t, dir), a, hash)
}

func TestBothBackendsHaveTheSameSchema(t *testing.T) {
	dir := t.TempDir()
	postgresOnly(t, dir)
	pg, lite := openDB(t, dir), openLite(t, t.TempDir())
	compare := func(what, queryLite, queryPG string, change func(string) string) {
		t.Helper()
		want, got := lines(t, lite.db, queryLite), lines(t, pg.db, queryPG)
		for i, s := range want {
			want[i] = change(s)
		}
		if slices.Sort(want); len(want) == 0 || !slices.Equal(got, want) {
			t.Errorf("%s\n%s\nwant\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	same := func(s string) string { return s }
	compare("columns", `SELECT m.name||' '||c.name||' '||c.type||' '||(c."notnull" OR c.pk>0)||' '||c.cid||' '||c.pk
FROM sqlite_master m JOIN pragma_table_info(m.name) c WHERE m.type='table'`,
		`SELECT c.relname||' '||a.attname||' '||format_type(a.atttypid,a.atttypmod)||' '||
a.attnotnull::int||' '||(a.attnum-1)||' '||coalesce(array_position(i.indkey::int2[],a.attnum)+1,0) FROM pg_class c
JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
LEFT JOIN pg_index i ON i.indrelid=c.oid AND i.indisprimary
WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind='r' AND c.relname<>'schema_version'`, postgresType)
	compare("indexes", `SELECT m.name||' '||i.name||' '||i."unique"||' '||c.name FROM sqlite_master m
JOIN pragma_index_list(m.name) i JOIN pragma_index_info(i.name) c WHERE m.type='table' AND i.origin='c'`,
		`SELECT t.relname||' '||x.relname||' '||i.indisunique::int||' '||a.attname FROM pg_index i
JOIN pg_class t ON t.oid=i.indrelid JOIN pg_class x ON x.oid=i.indexrelid
JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=ANY(i.indkey)
WHERE t.relnamespace=current_schema()::regnamespace AND NOT i.indisprimary`, same)
	compare("foreign keys", `SELECT m.name||' '||f."from"||' '||f."table"||' '||f."to" FROM sqlite_master m
JOIN pragma_foreign_key_list(m.name) f WHERE m.type='table'`,
		`SELECT t.relname||' '||a.attname||' '||r.relname||' '||b.attname FROM pg_constraint c
JOIN pg_class t ON t.oid=c.conrelid JOIN pg_class r ON r.oid=c.confrelid
CROSS JOIN unnest(c.conkey,c.confkey) k(own,other)
JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=k.own JOIN pg_attribute b ON b.attrelid=r.oid AND b.attnum=k.other
WHERE c.contype='f' AND t.relnamespace=current_schema()::regnamespace`, same)
}

// postgresType turns a column of SQLite into the one of PostgreSQL, where all account and report IDs are UUIDs.
func postgresType(column string) string {
	f := strings.Fields(column)
	if slices.Contains([]string{"owner", "account", "report"}, f[1]) ||
		f[1] == "id" && (f[0] == "accounts" || f[0] == reportTable) {
		return strings.Replace(column, " TEXT ", " uuid ", 1)
	}
	return strings.NewReplacer(" INTEGER ", " bigint ", " TEXT ", " text ", " BLOB ", " bytea ",
		" REAL ", " double precision ").Replace(column)
}

func TestStoreEnforcesForeignKeys(t *testing.T) {
	sqliteOnly(t)
	var on bool
	db := openDB(t, t.TempDir())
	if err := db.db.QueryRowContext(t.Context(), "PRAGMA foreign_keys").Scan(&on); err != nil || !on {
		t.Fatal(on, err)
	}
}
