package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	busyTimeout  = 5000
	readyTimeout = 500
	probeSize    = 4096
)

// Ready reports whether a save can succeed now.
func (s *Store) Ready(ctx context.Context) error { return s.ready(ctx, s.db.pool) }

// ready checks that the write lock is free and the volume accepts data.
func (sqliteBackend) ready(ctx context.Context, db *sql.DB) error {
	ctx, cancel := context.WithTimeout(ctx, 2*readyTimeout*time.Millisecond)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	var file string
	if err = conn.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").
		Scan(&file); err != nil {
		return err
	}
	// The connection is shared, so restore its settings even when ctx has ended.
	keep := context.WithoutCancel(ctx)
	if _, err = conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout=%d", readyTimeout)); err != nil {
		return err
	}
	_, err = conn.ExecContext(keep, "BEGIN IMMEDIATE")
	if err == nil {
		_, err = conn.ExecContext(keep, "ROLLBACK")
	}
	_, reset := conn.ExecContext(keep, fmt.Sprintf("PRAGMA busy_timeout=%d", busyTimeout))
	return errors.Join(err, reset, writable(filepath.Dir(file)))
}

// writable catches a full or read-only volume, which an uncommitted transaction does not reach.
func writable(dir string) error {
	f, err := os.CreateTemp(dir, "ready-*")
	if err != nil {
		return err
	}
	_, err = f.Write(make([]byte, probeSize))
	return errors.Join(err, f.Close(), os.Remove(f.Name()))
}
