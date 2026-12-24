package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// withoutGrants leaves out the sessions and codes of accounts, which a restore removes.
func withoutGrants(state []string) []string {
	return slices.DeleteFunc(slices.Clone(state), func(s string) bool {
		return strings.HasPrefix(s, "account_sessions[") || strings.HasPrefix(s, "account_codes[")
	})
}

func TestEveryWriteKeepsTheOwners(t *testing.T) {
	a, _ := vehicles(t)
	prepare := func() (*Store, map[string]func(string) error) {
		db := openDB(t, t.TempDir())
		accountWithReport(t, db.db.pool, "first", a)
		return db, allWrites(t, db, a)
	}
	_, all := prepare()
	for name := range all {
		db, writes := prepare()
		if err := writes[name](session(t, db, a)); err != nil && !errors.Is(err, ErrDenied) {
			t.Errorf("%s: %v", name, err)
		}
		if err := sameOwners(t.Context(), db.db.pool); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// loseOwner removes the owner of the rows in one table. A report without an owner needs entries without one.
func loseOwner(table string) []string {
	tables := []string{table}
	if table == reportTable {
		tables = append(slices.Clone(entryTables), table)
	}
	for i, name := range tables {
		tables[i] = "UPDATE " + name + " SET owner=NULL"
	}
	return tables
}

// The foreign keys accept all of these changes.
func TestLostOwnerIsFound(t *testing.T) {
	a, _ := vehicles(t)
	for _, table := range replacedTables {
		t.Run(table, func(t *testing.T) {
			db := openDB(t, t.TempDir())
			seed(t, db, a, time.Now())
			o := accountWithReport(t, db.db.pool, "first", a)
			if err := sameOwners(t.Context(), db.db.pool); err != nil {
				t.Fatal("found a difference in good data", err)
			}
			if err := inOneTransaction(t, db.db.pool, loseOwner(table)...); err != nil {
				t.Fatal("the database refuses it already", err)
			}
			err := sameOwners(t.Context(), db.db.pool)
			if err == nil || !strings.HasPrefix(err.Error(), "table "+table+" ") {
				t.Fatal("not found", err)
			}
			for _, id := range []string{o.account, o.vehicle, o.report} {
				if strings.Contains(err.Error(), id) {
					t.Error("the message contains an ID", err)
				}
			}
		})
	}
}

// inconsistent has changes that another tool can make in a file, with a word of the error.
var inconsistent = map[string]struct{ statement, word string }{
	"entry without its owner":     {"UPDATE confirmations SET owner=NULL", "confirmations has"},
	"entry with another owner":    {"UPDATE captures SET owner=(SELECT max(id) FROM accounts)", "table"},
	"report with another owner":   {"UPDATE reports SET owner=(SELECT max(id) FROM accounts) WHERE owner<>''", "table"},
	"entry without its report":    {"INSERT INTO confirmations VALUES('canary','x',1,2,NULL,3)", "confirmations has"},
	"report with missing account": {"UPDATE reports SET owner='canary' WHERE owner IS NULL", reportTable},
	"unreadable account ID":       {"INSERT INTO accounts VALUES('canary','canary','user','',0,1)", "account"},
}

// twoAccounts writes a SQLite database with a VIN history and two accounts that have the same VIN.
func twoAccounts(t *testing.T, dir string) *Store {
	t.Helper()
	a, _ := vehicles(t)
	db := openLite(t, dir)
	seed(t, db, a, time.Now())
	accountWithReport(t, db.db.pool, "first", a)
	accountWithReport(t, db.db.pool, "second", a)
	return db
}

// refusedFile changes a backup of source and the file of source itself, and gives check the errors of all commands. No
// command may change its target.
func refusedFile(t *testing.T, source *Store, dir, statement string, check func(error) bool) {
	t.Helper()
	ctx, file := t.Context(), filepath.Join(t.TempDir(), "backup.db")
	if _, err := source.Backup(ctx, file); err != nil {
		t.Fatal(err)
	}
	edit(t, file, statement)
	target, intact := live(t)
	before := state(t, target.db.pool)
	_, restore := target.Restore(ctx, file)
	_, verify := Verify(ctx, file, t.TempDir())
	edit(t, filepath.Join(dir, databaseFile), statement)
	again := filepath.Join(t.TempDir(), "again.db")
	_, backup := source.Backup(ctx, again)
	for how, err := range map[string]error{"restore": restore, "dry run": verify, "backup": backup} {
		if wantNoCanary(t, err); !check(err) {
			t.Errorf("%s: %v", how, err)
		}
	}
	if _, err := os.Stat(again); !os.IsNotExist(err) {
		t.Error("kept the refused backup", err)
	}
	wantState(t, target.db.pool, before)
	intact()
}

func TestInconsistentBackupIsRefused(t *testing.T) {
	sqliteOnly(t)
	for name, c := range inconsistent {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			refusedFile(t, twoAccounts(t, dir), dir, c.statement, func(err error) bool {
				return strings.Contains(err.Error(), c.word)
			})
		})
	}
}

func TestInconsistentSourceIsNotCopied(t *testing.T) {
	for name, c := range inconsistent {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			dsn := postgresOnly(t, dir)
			twoAccounts(t, dir)
			edit(t, filepath.Join(dir, databaseFile), c.statement)
			_, err := CopyToPostgres(t.Context(), dir, dsn, true)
			if wantNoCanary(t, err); !strings.Contains(err.Error(), c.word) || errors.Is(err, ErrConflict) {
				t.Error(err)
			}
			target, err := connectPostgres(t.Context(), dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = target.Close() }()
			if left := state(t, target); len(left) != 0 {
				t.Error("the refused copy wrote", left)
			}
		})
	}
}

func TestRestoreEndsAccountSessions(t *testing.T) {
	sqliteOnly(t)
	ctx, copied := t.Context(), t.TempDir()
	file := filepath.Join(copied, databaseFile)
	source := twoAccounts(t, t.TempDir())
	a, _ := vehicles(t)
	token := session(t, source, a)
	want := state(t, source.db.pool)
	sum, err := source.Backup(ctx, file)
	if err != nil || sum.Accounts != 2 || sum.Unowned != 1 || sum.Reports != 3 {
		t.Fatal(sum, err)
	}
	target, _ := live(t)
	accountWithReport(t, target.db.pool, "third", a)
	if again, err := target.Restore(ctx, file); err != nil || again != sum {
		t.Fatal(again, err)
	}
	for _, table := range []string{"account_sessions", "account_codes"} {
		if rowCount(t, target, table) != 0 || rowCount(t, source, table) != 2 {
			t.Error("rows in", table)
		}
	}
	wantState(t, target.db.pool, withoutGrants(want))
	if _, err = target.Lookup(ctx, token, time.Now()); err != nil {
		t.Error("the restore ended a session of a VIN history", err)
	}
	wantState(t, openRaw(t, copied), want)
}

// wrongSummaries has changes of a file that keep the values readable, and values that are not.
var wrongSummaries = map[string]string{
	"no summary": "DELETE FROM summaries",
	"summary of another report": "UPDATE summaries SET (data,intervals)=(SELECT data,intervals FROM summaries o " +
		"WHERE o.report<>summaries.report)",
	"data of another report": "UPDATE summaries SET data=(SELECT data FROM summaries o WHERE o.report<>summaries.report)",
	"intervals of another report": "UPDATE summaries SET intervals=(SELECT intervals FROM summaries o " +
		"WHERE o.report<>summaries.report)",
	"empty data":      "UPDATE summaries SET data=CAST('null' AS BLOB)",
	"no intervals":    "UPDATE summaries SET intervals=CAST('null' AS BLOB)",
	"malformed data":  "UPDATE summaries SET data=X'7B'",
	"another profile": "UPDATE summaries SET profile=json_set(profile,'$.Variant.ID','canary')",
	"another engine":  "UPDATE summaries SET engine='canary'",
	// List decodes data without the column intervals.
	"intervals in data":               intervalsInData,
	"intervals in data of a snapshot": intervalsInData + ofSnapshots,
	"intervals in data, lower case":   strings.Replace(intervalsInData, "$.Intervals", "$.intervals", 1),
	"one interval less": `UPDATE summaries SET intervals=CAST(json_remove(CAST(intervals AS TEXT),'$[0]') AS BLOB)
WHERE intervals<>CAST('null' AS BLOB)`,
	"one interval more": `UPDATE summaries SET intervals=CAST(json_insert(CAST(intervals AS TEXT),'$[#]',json('{}'))
AS BLOB) WHERE intervals<>CAST('null' AS BLOB)`,
	"interval of a snapshot": "UPDATE summaries SET intervals=CAST('[{}]' AS BLOB)" + ofSnapshots,
	// The decoder uses the last one of two equal keys.
	"second kind": `UPDATE summaries SET data=CAST(substr(CAST(data AS TEXT),1,length(CAST(data AS TEXT))-1)||
',"Kind":"canary"}' AS BLOB)`,
}

const (
	intervalsInData = `UPDATE summaries SET data=CAST(json_set(CAST(data AS TEXT),'$.Intervals',
json('[{"Status":"canary"}]')) AS BLOB)`
	ofSnapshots = " WHERE intervals=CAST('null' AS BLOB)"
)

// unusedChanges are changes of a file that List, Past and the trend cannot notice.
var unusedChanges = map[string]string{
	"unknown field":      "UPDATE summaries SET data=CAST(json_set(CAST(data AS TEXT),'$.Canary',1) AS BLOB)",
	"first of two kinds": `UPDATE summaries SET data=CAST('{"Kind":"canary",'||substr(CAST(data AS TEXT),2) AS BLOB)`,
	"empty lists for null": `UPDATE summaries SET intervals=CAST('[]' AS BLOB),
data=CAST(json_set(CAST(data AS TEXT),'$.Intervals',json('[]')) AS BLOB)` + ofSnapshots,
}

func TestSummaryWithTheUsedValuesIsAccepted(t *testing.T) {
	sqliteOnly(t)
	for name, statement := range unusedChanges {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			db := twoRecordings(t, dir)
			a, _ := vehicles(t)
			before, err := db.List(t.Context(), a)
			if err != nil {
				t.Fatal(err)
			}
			edit(t, filepath.Join(dir, databaseFile), statement)
			if _, err = db.Backup(t.Context(), filepath.Join(t.TempDir(), "backup.db")); err != nil {
				t.Error(err)
			}
			after, err := db.List(t.Context(), a)
			if err != nil || len(after) != 2 {
				t.Fatal(len(after), err)
			}
			for i, e := range after {
				if e.Kind != before[i].Kind || !slices.Equal(e.Headline(), before[i].Headline()) || len(e.Intervals) != 0 {
					t.Errorf("%+v\nwant\n%+v", e, before[i])
				}
			}
		})
	}
}

// twoRecordings writes a SQLite database with different recordings of two vehicles with one ending, and a snapshot.
func twoRecordings(t *testing.T, dir string) *Store {
	t.Helper()
	db := openLite(t, dir)
	a, b := vehicles(t)
	seed(t, db, a, time.Now())
	for file, v := range map[string]Vehicle{"midtrip.csv": a, "duplicates.csv": b} {
		r, raw := analyzed(t, file)
		if _, err := db.Save(t.Context(), v, time.Now(), r, assumed(t), raw, ""); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestWrongSummaryIsRefused(t *testing.T) {
	sqliteOnly(t)
	for name, statement := range wrongSummaries {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			refusedFile(t, twoRecordings(t, dir), dir, statement, func(err error) bool { return errors.Is(err, errSummary) })
		})
	}
}

func TestWrongSummaryIsNotCopied(t *testing.T) {
	for name, statement := range wrongSummaries {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			dsn := postgresOnly(t, dir)
			twoRecordings(t, dir)
			edit(t, filepath.Join(dir, databaseFile), statement)
			_, err := CopyToPostgres(t.Context(), dir, dsn, true)
			if wantNoCanary(t, err); !errors.Is(err, errSummary) {
				t.Error(err)
			}
			target, err := connectPostgres(t.Context(), dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = target.Close() }()
			if left := state(t, target); len(left) != 0 {
				t.Error("the refused copy wrote", left)
			}
		})
	}
}
