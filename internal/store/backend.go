package store

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"
)

// backend holds what differs between SQLite and PostgreSQL. Every other statement of this package runs on both.
type backend interface {
	// Name is the name of the storage for the log.
	Name() string
	// lock keeps other writes for the vehicle out until tx ends. An empty key keeps out all writes.
	lock(ctx context.Context, tx *sql.Tx, vehicle string) error
	// skipLocked ends a subquery for rows to delete. It leaves out the rows that another write holds.
	skipLocked() string
	// ready reports whether a save can succeed now.
	ready(ctx context.Context, db *sql.DB) error
	// expire clears the inputs of expirable reports from before the cutoff and returns their number and size. One call
	// can leave some for the next one. It returns 0 reports at the end.
	expire(ctx context.Context, tx *sql.Tx, before, now int64) (int, int64, error)
	// space returns what an import in tx can use.
	space(ctx context.Context, tx *sql.Tx) (space, error)
	// flush completes a deletion as far as the application can do that. It waits at most the given milliseconds for the
	// readers of other processes.
	flush(ctx context.Context, db *sql.DB, wait int) error
}

// reader is the access of the store methods to the database without a transaction. It cannot write, so that every
// write needs exclusive and its lock. Only the code that manages the database itself uses the pool.
type reader struct{ pool *sql.DB }

func (r reader) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return r.pool.QueryContext(ctx, query, args...)
}

func (r reader) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return r.pool.QueryRowContext(ctx, query, args...)
}

// everything is the lock key for an operation that concerns all vehicles.
const everything = ""

// beforeCommit lets a test end a request between its last statement and the commit.
var beforeCommit = func(*sql.Tx) {}

// AfterCommit lets a test lose the answer of a successful commit. Only tests replace it.
var AfterCommit = func() error { return nil }

// exclusive runs write in a transaction that no other write for the vehicle overlaps.
func (s *Store) exclusive(ctx context.Context, vehicle string, write func(*sql.Tx) error) error {
	tx, err := s.db.pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.lock(ctx, tx, vehicle); err == nil {
		err = write(tx)
	}
	if err == nil {
		beforeCommit(tx)
		if err = tx.Commit(); err == nil {
			err = AfterCommit()
		}
	}
	// The end of ctx rolls tx back in the background. A statement or a commit after that only says ErrTxDone.
	if errors.Is(err, sql.ErrTxDone) && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// deleteEnded deletes the ended rows of all vehicles or accounts, but tx has the lock of one. So it does not wait for
// the rows that another write holds. The next call deletes them.
func (s *Store) deleteEnded(ctx context.Context, tx *sql.Tx, table, key string, now time.Time) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+key+" IN (SELECT "+key+" FROM "+table+
		" WHERE expires<=?"+s.skipLocked()+")", now.Unix())
	return err
}

// clock continues a given time. A wait for a lock or a connection can outlast a session or a setup code, so a
// comparison with their end needs the time after the wait.
func clock(now time.Time) func() time.Time {
	start := time.Now()
	return func() time.Time { return now.Add(time.Since(start)) }
}

type sqliteBackend struct {
	file       string
	unmeasured *sync.Once // logs that nobody can read the free space
}

func (sqliteBackend) Name() string { return "sqlite" }

// lock has nothing to do, because every transaction starts with BEGIN IMMEDIATE and SQLite has one writer.
func (sqliteBackend) lock(context.Context, *sql.Tx, string) error { return nil }

// skipLocked is empty, because no other write can hold a row.
func (sqliteBackend) skipLocked() string { return "" }

// expireStep bounds the bytes that one step of the retention clears. SQLite writes the cleared pages as zeros into the
// WAL first, so a step needs about as much free space.
const expireStep = 16 << 20

// expire clears one report after the other. One statement for all makes SQLite keep every changed page until its end.
func (sqliteBackend) expire(ctx context.Context, tx *sql.Tx, before, now int64) (int, int64, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,"+inputSize+",length(result) FROM reports"+expirable, before)
	if err != nil {
		return 0, 0, err
	}
	var ids []string
	var size, written int64 // an update also writes the result again
	for err == nil && written < expireStep && rows.Next() {
		var id string
		var input, result int64
		err = rows.Scan(&id, &input, &result)
		ids, size, written = append(ids, id), size+input, written+input+result
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return 0, 0, err
	}
	for _, id := range ids {
		if _, err = tx.ExecContext(ctx, "UPDATE reports SET "+clearInputs+" WHERE id=?", []byte{}, now, id); err != nil {
			return 0, 0, err
		}
	}
	return len(ids), size, nil
}

// ErrLogInUse says that a reader blocked the end of a write-ahead log for the whole wait.
var ErrLogInUse = errors.New("another process still reads the database, so its log cannot be emptied. Try again later")

// flush moves zeroed pages into the main file and truncates the WAL. SQLite waits for a reader, but not for another
// checkpoint, so flush repeats a refused one.
func (sqliteBackend) flush(ctx context.Context, db *sql.DB, wait int) error {
	return patient(ctx, db, wait, func(conn *sql.Conn) error {
		const pause = 20 * time.Millisecond
		for start := time.Now(); ; {
			var busy, frames, done int
			err := conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &done)
			if err != nil || busy == 0 {
				return err
			}
			if time.Since(start) >= time.Duration(wait)*time.Millisecond/2 {
				return ErrLogInUse
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(pause):
			}
		}
	})
}
