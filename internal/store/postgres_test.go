package store

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/pem"
	"io"
	"net"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/pgtest"
)

const canary, loopback = "canary", "127.0.0.1"

// openBackend opens the backend under test: PostgreSQL if the environment names a server, else SQLite. So the tests
// of this package are the shared conformance tests.
func openBackend(t *testing.T, dir string) (*Store, error) {
	t.Helper()
	if dsn := pgtest.DSN(t, dir); dsn != "" {
		return OpenPostgres(t.Context(), dsn)
	}
	return Open(dir)
}

// sqliteOnly keeps a test on SQLite, because it covers files, backups, the WAL or old schemas of SQLite.
func sqliteOnly(t *testing.T) {
	t.Helper()
	t.Setenv(pgtest.Env, "")
}

func postgresOnly(t *testing.T, dir string) string {
	t.Helper()
	dsn := pgtest.DSN(t, dir)
	if dsn == "" {
		t.Skip("needs " + pgtest.Env)
	}
	return dsn
}

// trap makes a statement on the table fail in the middle of a transaction, until the returned function runs.
func trap(t *testing.T, db *Store, event, table string) func() {
	t.Helper()
	exec := func(statement string) {
		t.Helper()
		if _, err := db.db.pool.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	if db.backend == (sqliteBackend{}) {
		exec("CREATE TRIGGER trap " + event + " ON " + table + " BEGIN SELECT RAISE(ABORT,'interrupted'); END")
		return func() { exec("DROP TRIGGER trap") }
	}
	exec("CREATE FUNCTION trap() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE 'interrupted'; END$$")
	exec("CREATE TRIGGER trap " + event + " ON " + table + " FOR EACH ROW EXECUTE FUNCTION trap()")
	return func() { exec("DROP TRIGGER trap ON " + table) }
}

func wantNoCanary(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("no error")
	}
	if strings.Contains(strings.ToLower(err.Error()), canary) {
		t.Fatal("the error contains private data")
	}
}

func TestRebind(t *testing.T) {
	for in, want := range map[string]string{
		"SELECT 1":                        "SELECT 1",
		"VALUES(?,?,1,?)":                 "VALUES($1,$2,1,$3)",
		"vehicle=?1 AND x=?2 AND y=?1":    "vehicle=$1 AND x=$2 AND y=$1",
		"a=? OR b=? -- eleven: ?????????": "a=$1 OR b=$2 -- eleven: $3$4$5$6$7$8$9$10$11",
	} {
		if got := rebind(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}

func TestPostgresNeedsADecisionAboutEncryption(t *testing.T) {
	const base = "postgres://canary:canary@db.example.test/canary"
	for query, ok := range map[string]bool{"": false, "?sslmode=prefer": false, "?sslmode=allow": false,
		"?sslmode=disable": true, "?sslmode=require": true, "?sslmode=verify-full": true} {
		cfg, err := pgConfig(base + query)
		if (err == nil) != ok {
			t.Errorf("%q: %v", query, err)
		}
		if err != nil {
			wantNoCanary(t, err)
			if !strings.Contains(err.Error(), "sslmode") {
				t.Errorf("%q: the error names no remedy: %v", query, err)
			}
		} else if encrypted := cfg.TLSConfig != nil; encrypted != (query != "?sslmode=disable") {
			t.Errorf("%q: encrypted %v", query, encrypted)
		}
	}
	if _, err := pgConfig("host=/run/postgresql user=canary dbname=canary"); err != nil {
		t.Error("a local socket needs no TLS", err)
	}
}

func TestPostgresErrorsHideTheConnectionString(t *testing.T) {
	for name, dsn := range map[string]string{
		"refused":        "postgres://canary:canary@127.0.0.1:1/canary?sslmode=disable",
		"malformed URL":  "postgres://canary:canary%zz@127.0.0.1/canary",
		"malformed text": "host=127.0.0.1 user=canary password=canary port=canary",
		"unknown host":   "postgres://canary:canary@canary.invalid/canary?sslmode=disable",
		"unknown mode":   "postgres://canary:canary@127.0.0.1/canary?sslmode=canary",
		"no certificate": "postgres://canary:canary@127.0.0.1/canary?sslmode=verify-full&sslrootcert=/canary.pem",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := OpenPostgres(t.Context(), dsn)
			wantNoCanary(t, err)
		})
	}
}

func TestPostgresServerErrorsHideData(t *testing.T) {
	dsn := postgresOnly(t, t.TempDir())
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("bad test DSN")
	}
	wrongUser, wrongDatabase := *u, *u
	wrongUser.User, wrongDatabase.Path = url.UserPassword("canary_user", "canary_password"), "/canary_database"
	for want, target := range map[string]string{"login": wrongUser.String(), "database": wrongDatabase.String()} {
		_, err := OpenPostgres(t.Context(), target)
		wantNoCanary(t, err)
		if !strings.Contains(err.Error(), want) {
			t.Error("no hint about the", want)
		}
	}
	db, err := OpenPostgres(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.db.pool.ExecContext(t.Context(), "SELECT 'canary value'::bigint")
	wantNoCanary(t, err)
	_, err = db.db.pool.ExecContext(t.Context(), "INSERT INTO captures VALUES(?,?,1)", "canary report", "2025-01-01")
	wantNoCanary(t, err)
	var id string
	err = db.db.QueryRowContext(t.Context(), "SELECT 'canary value'::json->>'x'").Scan(&id)
	wantNoCanary(t, err)
	rows, err := db.db.pool.QueryContext(t.Context(), "SELECT 6/(3-g) FROM generate_series(1,5) g")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	n := 0
	for rows.Next() {
		n++
	}
	if n != 2 || rows.Err() == nil || !strings.Contains(rows.Err().Error(), "22012") {
		t.Error("an error between rows was lost", n, rows.Err())
	}
}

// certified starts a server that speaks only the TLS negotiation of PostgreSQL. It reports whether a client sent its
// user name, and returns the file with the root certificate.
func certified(t *testing.T, encrypts bool) (string, string, <-chan bool) {
	t.Helper()
	web := httptest.NewTLSServer(nil)
	t.Cleanup(web.Close)
	root := filepath.Join(t.TempDir(), "ca.pem")
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: web.Certificate().Raw})
	if err := os.WriteFile(root, block, 0600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	seen := make(chan bool, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			seen <- false
			return
		}
		defer func() { _ = conn.Close() }()
		seen <- startup(conn, &tls.Config{Certificates: web.TLS.Certificates}, encrypts)
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port, root, seen
}

func startup(conn net.Conn, cfg *tls.Config, encrypts bool) bool {
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(conn, make([]byte, 8)); err != nil {
		return false
	}
	answer := "N"
	if encrypts {
		answer = "S"
	}
	if _, err := io.WriteString(conn, answer); err != nil {
		return false
	}
	var stream io.Reader = conn
	if encrypts {
		stream = tls.Server(conn, cfg)
	}
	message := make([]byte, 512)
	n, _ := stream.Read(message)
	return strings.Contains(string(message[:n]), canary)
}

func TestPostgresVerifiesTheServer(t *testing.T) {
	for name, c := range map[string]struct {
		host               string
		trusted, encrypted bool
	}{"trusted": {loopback, true, true}, "other host": {"localhost", true, true},
		"unknown root": {loopback, false, true}, "no TLS": {loopback, true, false}} {
		t.Run(name, func(t *testing.T) {
			port, root, seen := certified(t, c.encrypted)
			dsn := "postgres://canary:canary@" + c.host + ":" + port + "/canary?sslmode=verify-full"
			if c.trusted {
				dsn += "&sslrootcert=" + url.QueryEscape(root)
			}
			_, err := OpenPostgres(t.Context(), dsn)
			wantNoCanary(t, err)
			if reached := <-seen; reached != (name == "trusted") {
				t.Error("user name sent:", reached, err)
			}
			if (name == "other host" || name == "unknown root") && !strings.Contains(err.Error(), "certificate") {
				t.Error("the error does not name the certificate:", err)
			}
		})
	}
}

// Every new migration needs a script for both backends.
func TestBothBackendsHaveTheSameVersion(t *testing.T) {
	if got := pgFirst + len(pgMigrations) - 1; got != len(migrations) {
		t.Fatalf("PostgreSQL ends at schema %d, SQLite at %d", got, len(migrations))
	}
}

// execute writes past the methods of the store, without their lock.
func execute(t *testing.T, db *Store, statement string) (sql.Result, error) {
	t.Helper()
	return db.db.pool.ExecContext(t.Context(), statement)
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func lines(t *testing.T, db querier, query string) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err = rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func TestBothBackendsHaveTheSameSchema(t *testing.T) {
	dir := t.TempDir()
	postgresOnly(t, dir)
	pg := openDB(t, dir)
	lite, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lite.Close() })
	columns := lines(t, lite.db, `SELECT m.name||' '||c.name||' '||c.type||' '||(c."notnull" OR c.pk>0)||' '||c.cid||' '||
c.pk FROM sqlite_master m JOIN pragma_table_info(m.name) c WHERE m.type='table'`)
	types := strings.NewReplacer(" INTEGER ", " bigint ", " TEXT ", " text ", " BLOB ", " bytea ",
		" REAL ", " double precision ")
	for i, c := range columns {
		columns[i] = types.Replace(c)
	}
	got := lines(t, pg.db, `SELECT c.relname||' '||a.attname||' '||format_type(a.atttypid,a.atttypmod)||' '||
a.attnotnull::int||' '||(a.attnum-1)||' '||coalesce(array_position(i.indkey::int2[],a.attnum)+1,0) FROM pg_class c
JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
LEFT JOIN pg_index i ON i.indrelid=c.oid AND i.indisprimary
WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind='r' AND c.relname<>'schema_version'`)
	if slices.Sort(columns); !slices.Equal(got, columns) {
		t.Errorf("columns\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(columns, "\n"))
	}
	indexes := lines(t, lite.db, "SELECT name||' '||tbl_name FROM sqlite_master WHERE type='index' AND sql<>''")
	got = lines(t, pg.db, `SELECT indexname||' '||tablename FROM pg_indexes
WHERE schemaname=current_schema() AND indexname NOT LIKE '%_pkey'`)
	if !slices.Equal(got, indexes) {
		t.Errorf("indexes %q, want %q", got, indexes)
	}
}

func TestPostgresInstancesStartTogether(t *testing.T) {
	dsn := postgresOnly(t, t.TempDir())
	const instances = 6
	errs := make(chan error, instances)
	for range instances {
		go func() {
			db, err := OpenPostgres(t.Context(), dsn)
			if err == nil {
				err = db.Close()
			}
			errs <- err
		}()
	}
	for range instances {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	db, err := OpenPostgres(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if v := lines(t, db.db, "SELECT version::text FROM schema_version"); len(v) != 1 {
		t.Error("versions", v)
	}
	if n := db.db.pool.Stats().MaxOpenConnections; n != pgConns {
		t.Error("unbounded pool", n)
	}
}

func TestPostgresRefusesOtherVersions(t *testing.T) {
	dir := t.TempDir()
	dsn := postgresOnly(t, dir)
	db := openDB(t, dir)
	for _, version := range []int{len(migrations) + 1, pgFirst - 1, 0} {
		if _, err := db.db.pool.ExecContext(t.Context(), "UPDATE schema_version SET version=?", version); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenPostgres(t.Context(), dsn); err == nil || !strings.Contains(err.Error(), "schema version") {
			t.Error(version, err)
		}
		if db.Ready(t.Context()) == nil {
			t.Error("ready with schema", version)
		}
	}
}

func TestPostgresReady(t *testing.T) {
	dir := t.TempDir()
	dsn := postgresOnly(t, dir)
	db := openDB(t, dir)
	if err := db.Ready(t.Context()); err != nil {
		t.Fatal(err)
	}
	standby, err := OpenPostgres(t.Context(), dsn+"&default_transaction_read_only=on")
	if err != nil {
		t.Fatal(err)
	}
	if standby.Ready(t.Context()) == nil {
		t.Error("ready although the server refuses writes")
	}
	if err = standby.Close(); err != nil || standby.Ready(t.Context()) == nil {
		t.Error("ready with a closed database", err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if db.Ready(ended) == nil {
		t.Error("ready without an answer")
	}
}
