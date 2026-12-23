// Package pgtest gives tests a private schema on the PostgreSQL server that an environment variable names.
package pgtest

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the pgx driver
)

// Env holds the DSN of the test server as a URL. Without it, the tests use SQLite and need no service.
const Env = "PACKTRACE_TEST_DATABASE_URL"

// DSN returns a connection string for the schema that belongs to name, or "" without a server. Equal names share a
// schema, like a data directory. The end of the test drops it.
func DSN(t *testing.T, name string) string {
	t.Helper()
	base := os.Getenv(Env)
	if base == "" {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(Env + " is not a URL")
	}
	sum := sha256.Sum256([]byte(name))
	schema := "t" + hex.EncodeToString(sum[:12])
	run(t, base, "CREATE SCHEMA IF NOT EXISTS "+schema)
	t.Cleanup(func() { run(t, base, "DROP SCHEMA IF EXISTS "+schema+" CASCADE") })
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}

func run(t *testing.T, dsn, statement string) {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open the test server")
	}
	defer func() { _ = db.Close() }()
	if _, err = db.ExecContext(context.Background(), statement); err != nil {
		t.Fatal("the test server refused a schema change")
	}
}
