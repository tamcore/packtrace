package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

const (
	// pgFirst is the schema version that the first PostgreSQL script creates.
	pgFirst = 10
	// pgConns limits the connections of one process.
	pgConns     = 10
	pgIdle      = 5 * time.Minute
	pgLifetime  = time.Hour
	pgStart     = 15 * time.Second
	pgReadyTime = time.Second
)

var (
	//go:embed pg010.sql
	pgSchema10 string
	//go:embed pg011.sql
	pgSchema11 string
	//go:embed pg012.sql
	pgSchema12 string
	//go:embed pg013.sql
	pgSchema13 string
	//go:embed pg014.sql
	pgSchema14 string
	// pgMigrations continues with one script for every later SQLite migration.
	pgMigrations = []string{pgSchema10, pgSchema11, pgSchema12, pgSchema13, pgSchema14}
)

type postgresBackend struct{}

func (postgresBackend) Name() string { return "postgresql" }

// OpenPostgres connects to the server that dsn names and upgrades its schema. Errors never contain a part of dsn.
func OpenPostgres(ctx context.Context, dsn string) (*Store, error) {
	db, err := connectPostgres(ctx, dsn)
	if err != nil {
		return nil, err
	}
	s := &Store{reader{db}, postgresBackend{}}
	if err = s.migrate(ctx); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return s, nil
}

func connectPostgres(ctx context.Context, dsn string) (*sql.DB, error) {
	cfg, err := pgConfig(dsn)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector{stdlib.GetConnector(*cfg)})
	db.SetMaxOpenConns(pgConns)
	db.SetConnMaxIdleTime(pgIdle)
	db.SetConnMaxLifetime(pgLifetime)
	ctx, cancel := context.WithTimeout(ctx, pgStart)
	defer cancel()
	if err = db.PingContext(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("cannot connect to PostgreSQL: %w", err), db.Close())
	}
	return db, nil
}

// pgConfig refuses a DSN that can fall back to an unencrypted connection without saying so.
func pgConfig(dsn string) (*pgx.ConnConfig, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("the PostgreSQL connection string is malformed or names an unreadable certificate")
	}
	encrypted := map[string]bool{endpoint(cfg.Host, cfg.Port): cfg.TLSConfig != nil}
	for _, f := range cfg.Fallbacks {
		at, tls := endpoint(f.Host, f.Port), f.TLSConfig != nil
		if earlier, ok := encrypted[at]; ok && earlier != tls {
			return nil, errors.New("set sslmode in the PostgreSQL connection string: verify-full, " +
				"or disable if the network needs no encryption")
		}
		encrypted[at] = tls
	}
	return cfg, nil
}

func endpoint(host string, port uint16) string {
	return net.JoinHostPort(host, strconv.Itoa(int(port)))
}

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.db.pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = upgradePostgres(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// upgradePostgres keeps out all other writes and instances until tx ends, however long their work takes.
func upgradePostgres(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "SELECT "+ownSchema); err != nil {
		return err
	}
	version := 0
	var known bool
	if err := tx.QueryRowContext(ctx, "SELECT to_regclass('schema_version') IS NOT NULL").Scan(&known); err != nil {
		return err
	}
	if known {
		if err := tx.QueryRowContext(ctx, "SELECT version FROM schema_version").Scan(&version); err != nil {
			return err
		}
		if version < pgFirst || version > len(migrations) {
			return errors.New("unsupported schema version")
		}
	}
	first := max(version-pgFirst+1, 0)
	for i, m := range pgMigrations[first:] {
		if err := refuseOldData(ctx, tx, pgFirst+first+i); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, m, pgx.QueryExecModeSimpleProtocol); err != nil {
			return fmt.Errorf("cannot upgrade the schema: %w", err)
		}
		if err := addSummaries(ctx, tx, pgFirst+first+i); err != nil {
			return err
		}
	}
	return nil
}

// The advisory locks end with their transaction. Every write shares the schema lock and owns the lock of its vehicle,
// so that vehicles do not wait for each other. Upgrades, copies and retention own the schema lock.
const (
	schemaKey   = "hashtext('packtrace'),hashtext(current_schema())"
	ownSchema   = "pg_advisory_xact_lock(" + schemaKey + ")"
	shareSchema = "pg_advisory_xact_lock_shared(" + schemaKey + ")"
	ownVehicle  = "pg_advisory_xact_lock(hashtextextended(current_schema()||?,0))"
	// A write fails instead of waiting forever, and an instance that lost its network frees its locks.
	limits = "set_config('lock_timeout','5s',true),set_config('idle_in_transaction_session_timeout','60s',true)"
)

func (postgresBackend) lock(ctx context.Context, tx *sql.Tx, vehicle string) error {
	if vehicle == everything {
		_, err := tx.ExecContext(ctx, "SELECT "+limits+","+ownSchema)
		return err
	}
	_, err := tx.ExecContext(ctx, "SELECT "+limits+","+shareSchema+","+ownVehicle, vehicle)
	return err
}

func (postgresBackend) skipLocked() string { return " FOR UPDATE SKIP LOCKED" }

// ready asks for a server that accepts writes and still has the schema of this build. It writes nothing.
func (postgresBackend) ready(ctx context.Context, db *sql.DB) error {
	ctx, cancel := context.WithTimeout(ctx, pgReadyTime)
	defer cancel()
	var writable, current bool
	if err := db.QueryRowContext(ctx, `SELECT current_setting('transaction_read_only')='off',version=?
FROM schema_version`, len(migrations)).Scan(&writable, &current); err != nil {
		return err
	}
	if !writable {
		return errors.New("PostgreSQL accepts no writes")
	}
	if !current {
		return errors.New("another release changed the schema")
	}
	return nil
}

// expire uses one statement, because all other writes wait for the schema lock during each round trip.
func (postgresBackend) expire(ctx context.Context, tx *sql.Tx, before, now int64) (n int, size int64, err error) {
	if err = tx.QueryRowContext(ctx, countExpirable, before).Scan(&n, &size); err != nil || n == 0 {
		return 0, 0, err
	}
	_, err = tx.ExecContext(ctx, "UPDATE reports SET "+clearInputs+expirable, []byte{}, now, before)
	return n, size, err
}

// flush has nothing to do. PostgreSQL frees deleted rows with its own vacuum.
func (postgresBackend) flush(context.Context, *sql.DB, int) error { return nil }

// space has no limit. The operator watches the disk of the server.
func (postgresBackend) space(context.Context, *sql.Tx) (space, error) { return unlimited, nil }
