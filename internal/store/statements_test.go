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
)

// The former statements for the statistics and the retention. They needed a temporary file as large as the reports.
const (
	groupedStats = `SELECT CASE WHEN created>=? THEN 0 WHEN created>=? THEN 1 WHEN created>=? THEN 2 ELSE 3 END AS b,
count(*),count(*)-count(inputs_expired),sum(` + inputSize + `),sum(length(result)) FROM reports GROUP BY b`
	oldReports = " WHERE created<? AND inputs_expired IS NULL"
)

// mixed saves reports of two vehicles with one or two inputs around every given time. Some have no inputs any more.
func mixed(t *testing.T, times ...time.Time) *Store {
	t.Helper()
	db := openDB(t, t.TempDir())
	a, b := vehicles(t)
	r, _ := snapshot(t)
	size := 0
	for _, at := range times {
		for _, step := range []time.Duration{-time.Hour, -1, 0, 1, time.Hour} {
			for i, v := range []Vehicle{a, b} {
				size++
				raw := []string{strings.Repeat("a", size), strings.Repeat("b", 3*size)}[:1+(size/2+i)%2]
				if _, err := db.Save(t.Context(), v, at.Add(step), r, assumed(t), raw, ""); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if n, _ := expireAtOnce(t, db, slices.MinFunc(times, time.Time.Compare)); n != 4 {
		t.Fatal("reports without inputs", n)
	}
	return db
}

func expireAtOnce(t *testing.T, db *Store, before time.Time) (n int, size int64) {
	t.Helper()
	err := db.exclusive(t.Context(), everything, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(t.Context(), "SELECT count(*),coalesce(sum("+inputSize+"),0) FROM reports"+oldReports,
			before.UnixNano()).Scan(&n, &size)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(t.Context(), "UPDATE reports SET "+clearInputs+oldReports, []byte{},
			time.Now().UnixNano(), before.UnixNano())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n, size
}

// content describes every report without its random ID.
func content(t *testing.T, db *Store) []string {
	t.Helper()
	rows, err := db.db.QueryContext(t.Context(), `SELECT vehicle,created,result,first_export,second_export,
second_export IS NULL,inputs_expired IS NULL FROM reports`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var vehicle string
		var created int64
		var result, first, second []byte
		var single, kept bool
		if err = rows.Scan(&vehicle, &created, &result, &first, &second, &single, &kept); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%d %s %s %q %q %v %v", created, vehicle, result, first, second, single, kept))
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func TestExpireEqualsOneStatement(t *testing.T) {
	first, cutoff := time.Unix(1_600_000_000, 0), time.Unix(1_700_000_000, 5)
	for _, before := range []time.Time{first, cutoff, cutoff.Add(1), cutoff.Add(2 * time.Hour)} {
		one, each := mixed(t, first, cutoff), mixed(t, first, cutoff)
		start := content(t, each)
		if !slices.Equal(start, content(t, one)) {
			t.Fatal("the databases differ at the start")
		}
		dry, dryBytes, err := each.Expire(t.Context(), before, false)
		if err != nil || !slices.Equal(content(t, each), start) {
			t.Fatal("a dry run changed the reports", err)
		}
		n, size, err := each.Expire(t.Context(), before, true)
		wantN, wantSize := expireAtOnce(t, one, before)
		if err != nil || n != wantN || size != wantSize || dry != n || dryBytes != size {
			t.Errorf("%v: %d reports, %d bytes, want %d and %d: %v", before, n, size, wantN, wantSize, err)
		}
		if !slices.Equal(content(t, each), content(t, one)) {
			t.Errorf("%v: another report lost its inputs", before)
		}
		if unchanged := slices.Equal(content(t, each), start); unchanged != (n == 0) {
			t.Errorf("%v: %d reports, unchanged %v", before, n, unchanged)
		}
	}
}

// The index accepts the first report without inputs and refuses the second one.
func TestExpireStepIsOneTransaction(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	r, _ := snapshot(t)
	for i := range 4 {
		raw := []string{strings.Repeat("a", i+1), "b"}
		if _, err := db.Save(t.Context(), a, time.Unix(int64(i), 0), r, assumed(t), raw, ""); err != nil {
			t.Fatal(err)
		}
	}
	const index = "CREATE UNIQUE INDEX one_empty ON reports(first_export)"
	if _, err := db.db.pool.ExecContext(t.Context(), index); err != nil {
		t.Fatal(err)
	}
	start := content(t, db)
	if n, size, err := db.Expire(t.Context(), time.Unix(9, 0), true); err == nil || n != 0 || size != 0 {
		t.Fatal("the second report must fail", n, size, err)
	}
	if !slices.Equal(content(t, db), start) {
		t.Fatal("a failed retention changed a report")
	}
}

// bulky saves reports whose inputs have together eight times the size of one step.
func bulky(t *testing.T) (*Store, string) {
	t.Helper()
	sqliteOnly(t)
	dir := t.TempDir()
	db := openDB(t, dir)
	a, _ := vehicles(t)
	r, _ := snapshot(t)
	for i := range 8 {
		raw := []string{strings.Repeat("a", expireStep)}
		if _, err := db.Save(t.Context(), a, time.Unix(int64(i), 0), r, assumed(t), raw, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.checkpoint(t.Context()); err != nil {
		t.Fatal(err)
	}
	return db, filepath.Join(dir, databaseFile+"-wal")
}

// SQLite writes the cleared inputs as zeros into its log first. A full volume must not stop the retention.
func TestRetentionNeedsLittleSpace(t *testing.T) {
	db, log := bulky(t)
	largest := int64(0)
	t.Cleanup(func() { beforeCommit = func(*sql.Tx) {} })
	beforeCommit = func(*sql.Tx) {
		if info, err := os.Stat(log); err == nil {
			largest = max(largest, info.Size())
		}
	}
	n, size, err := db.Expire(t.Context(), time.Unix(99, 0), true)
	if err != nil || n != 8 || size != 8*expireStep {
		t.Fatal(n, size, err)
	}
	if largest == 0 || largest > 3*expireStep {
		t.Errorf("the log had %d MiB for %d MiB of inputs", largest>>20, size>>20)
	}
	if info, err := os.Stat(log); err != nil || info.Size() != 0 {
		t.Error("the log keeps its size", err)
	}
}

func TestFailedRetentionKeepsItsFinishedSteps(t *testing.T) {
	db, log := bulky(t)
	put(t, db.db.pool, `CREATE TRIGGER late BEFORE UPDATE ON reports
WHEN (SELECT count(*) FROM reports WHERE inputs_expired IS NOT NULL)=3 BEGIN SELECT RAISE(ABORT,'full'); END`)
	n, size, err := db.Expire(t.Context(), time.Unix(99, 0), true)
	if err == nil || n != 3 || size != 3*expireStep {
		t.Fatal("want three finished steps", n, size, err)
	}
	if info, err := os.Stat(log); err != nil || info.Size() != 0 {
		t.Error("the failed retention keeps the space of its log", err)
	}
	put(t, db.db.pool, "DROP TRIGGER late")
	if n, _, err = db.Expire(t.Context(), time.Unix(99, 0), true); err != nil || n != 5 {
		t.Error("the repetition must do the rest", n, err)
	}
}

// longReader reads the database of the log in a transaction and returns its number of reports.
func longReader(t *testing.T, log string) (*sql.Tx, int) {
	t.Helper()
	reader, err := openRaw(t, filepath.Dir(log)).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var reports int
	if err = reader.QueryRowContext(t.Context(), "SELECT count(*) FROM reports").Scan(&reports); err != nil {
		t.Fatal(err)
	}
	return reader, reports
}

// The removed inputs stay in the log until the reader ends, also when no other report is left to do.
func TestRetentionIsNotCompleteBeforeTheLogIsEmpty(t *testing.T) {
	db, log := bulky(t)
	put(t, db.db.pool, "PRAGMA busy_timeout=50")
	reader, _ := longReader(t, log)
	oldest := time.Unix(0, 1)
	for _, want := range []int{1, 0} {
		if n, _, err := db.Expire(t.Context(), oldest, true); !errors.Is(err, ErrLogInUse) || n != want {
			t.Error("the log still has its content", n, want, err)
		}
	}
	if err := reader.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n, _, err := db.Expire(t.Context(), oldest, true); err != nil || n != 0 {
		t.Error(n, err)
	}
	if info, err := os.Stat(log); err != nil || info.Size() != 0 {
		t.Error("the log keeps its content", err)
	}
}

// The log only grows while a reader needs its old content.
func TestRetentionStopsAtALongReader(t *testing.T) {
	db, log := bulky(t)
	put(t, db.db.pool, "PRAGMA busy_timeout=50")
	reader, reports := longReader(t, log)
	n, size, err := db.Expire(t.Context(), time.Unix(99, 0), true)
	if !errors.Is(err, ErrLogInUse) || n != 1 || size != expireStep {
		t.Error("want one finished step", n, size, err)
	}
	if info, err := os.Stat(log); err != nil || info.Size() > 2*expireStep {
		t.Error("the log grew with every step", err)
	}
	if err = db.checkpoint(t.Context()); err != nil {
		t.Error("a deletion must not fail because of a reader", err)
	}
	if err = reader.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n, _, err = db.Expire(t.Context(), time.Unix(99, 0), true); err != nil || n != reports-1 {
		t.Error("the repetition must do the rest", n, err)
	}
	if info, err := os.Stat(log); err != nil || info.Size() != 0 {
		t.Error("the log keeps its size", err)
	}
}

// Every other write waits for the schema lock, so the number of round trips must not grow with the reports.
func TestPostgresExpiresWithOneStatement(t *testing.T) {
	dir := t.TempDir()
	postgresOnly(t, dir)
	db := openDB(t, dir)
	a, _ := vehicles(t)
	r, _ := snapshot(t)
	const reports = 50
	for i := range reports {
		if _, err := db.Save(t.Context(), a, time.Unix(int64(i), 0), r, assumed(t), []string{"a"}, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, statement := range []string{"CREATE SEQUENCE updates",
		"CREATE FUNCTION counted() RETURNS trigger LANGUAGE plpgsql AS " +
			"$$BEGIN PERFORM nextval('updates'); RETURN NULL; END$$",
		"CREATE TRIGGER counted AFTER UPDATE ON reports FOR EACH STATEMENT EXECUTE FUNCTION counted()"} {
		if _, err := db.db.pool.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	if n, _, err := db.Expire(t.Context(), time.Unix(reports, 0), true); err != nil || n != reports {
		t.Fatal(n, err)
	}
	var updates int
	const made = "SELECT last_value FROM updates WHERE is_called"
	if err := db.db.QueryRowContext(t.Context(), made).Scan(&updates); err != nil || updates != 1 {
		t.Fatal(updates, "statements for", reports, "reports", err)
	}
}

func TestStatsEqualGroupedStatement(t *testing.T) {
	now := time.Unix(1_800_000_000, 7)
	limits := []time.Time{now.Add(-30 * day), now.Add(-90 * day), now.Add(-365 * day), now.Add(-1000 * day)}
	db := mixed(t, limits...)
	got, err := db.Stats(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.db.QueryContext(t.Context(), groupedStats, limits[0].UnixNano(), limits[1].UnixNano(),
		limits[2].UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	found := 0
	for ; rows.Next(); found++ {
		var i int
		var want Bucket
		if err = rows.Scan(&i, &want.Reports, &want.WithInputs, &want.InputBytes, &want.ResultBytes); err != nil {
			t.Fatal(err)
		}
		if want.Label = got[i].Label; got[i] != want || want.Reports == 0 {
			t.Errorf("%+v, want %+v", got[i], want)
		}
	}
	if err = rows.Err(); err != nil || found != len(got) {
		t.Error(found, "buckets", err)
	}
}

// SQLite can use an index for a missing owner too. It would then read the reports of all VIN histories.
func TestStatementsSearchTheVehicleAndNotTheOwner(t *testing.T) {
	sqliteOnly(t)
	db := openDB(t, t.TempDir())
	a, _ := vehicles(t)
	const vehicle = "vehicle=?"
	for name, c := range map[string]struct{ query, want string }{
		"list":          {"SELECT " + entryFields + " FROM reports" + ofVehicle + " ORDER BY created DESC,id", vehicle},
		"number":        {"SELECT count(*) FROM reports" + ofVehicle, vehicle},
		"one report":    {"SELECT " + entryFields + " FROM reports" + ofVehicle + " AND id='x'", "id=?"},
		"tests":         {"SELECT data FROM independent_tests" + ofVehicle + " ORDER BY created,id", vehicle},
		"confirmations": {"SELECT x.algorithm FROM confirmations" + ofReport, vehicle},
	} {
		plan := ""
		rows, err := db.db.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+c.query, rowsOf(a)...)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id, parent, unused int
			var step string
			if err = rows.Scan(&id, &parent, &unused, &step); err != nil {
				t.Fatal(err)
			}
			plan += step + "\n"
		}
		if err = rows.Close(); err != nil || !strings.Contains(plan, c.want) {
			t.Errorf("%s: %v\n%s", name, err, plan)
		}
	}
}
