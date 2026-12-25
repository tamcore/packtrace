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
func (b sqliteBackend) ready(ctx context.Context, db *sql.DB) error {
	ctx, cancel := context.WithTimeout(ctx, 2*readyTimeout*time.Millisecond)
	defer cancel()
	err := patient(ctx, db, readyTimeout, func(conn *sql.Conn) error {
		keep := context.WithoutCancel(ctx)
		_, err := conn.ExecContext(keep, "BEGIN IMMEDIATE")
		if err == nil {
			_, err = conn.ExecContext(keep, "ROLLBACK")
		}
		return err
	})
	return errors.Join(err, writable(filepath.Dir(b.file)))
}

// patient runs do on a connection that waits at most the given milliseconds for a lock.
func patient(ctx context.Context, db *sql.DB, wait int, do func(*sql.Conn) error) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if _, err = conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout=%d", wait)); err != nil {
		return err
	}
	err = do(conn)
	// The connection is shared, so restore its settings even when ctx has ended.
	_, reset := conn.ExecContext(context.WithoutCancel(ctx), fmt.Sprintf("PRAGMA busy_timeout=%d", busyTimeout))
	return errors.Join(err, reset)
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
