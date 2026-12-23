package store

import (
	"context"
	"database/sql"
)

// backend holds what differs between SQLite and PostgreSQL. Every other statement of this package runs on both.
type backend interface {
	// Name is the name of the storage for the log.
	Name() string
	// lock keeps other writes for the vehicle out until tx ends. An empty key keeps out all writes.
	lock(ctx context.Context, tx *sql.Tx, vehicle string) error
	// ready reports whether a save can succeed now.
	ready(ctx context.Context, db *sql.DB) error
	// flush completes a deletion as far as the application can do that.
	flush(ctx context.Context, db *sql.DB) error
}

// everything is the lock key for an operation that concerns all vehicles.
const everything = ""

// exclusive runs write in a transaction that no other write for the vehicle overlaps.
func (s *Store) exclusive(ctx context.Context, vehicle string, write func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.lock(ctx, tx, vehicle); err != nil {
		return err
	}
	if err = write(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type sqliteBackend struct{}

func (sqliteBackend) Name() string { return "sqlite" }

// lock has nothing to do, because every transaction starts with BEGIN IMMEDIATE and SQLite has one writer.
func (sqliteBackend) lock(context.Context, *sql.Tx, string) error { return nil }

// flush moves zeroed pages into the main file and truncates the WAL when no reader blocks it.
func (sqliteBackend) flush(ctx context.Context, db *sql.DB) error {
	var busy, frames, done int
	return db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &done)
}
