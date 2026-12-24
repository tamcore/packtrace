package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"path/filepath"
	"strings"
)

// ErrConflict reports that the target already has data that differs from the source.
var ErrConflict = errors.New("the target already has other data")

// copied is a table for CopyToPostgres. Its first columns are the key.
type copied struct {
	name string
	keys int
}

// copiedTables is in the order of the references. Sessions and setup codes stay behind on purpose: they give access
// and end with the move.
var copiedTables = []copied{{"accounts", 1}, {"vehicles", 1}, {"reports", 1}, {"credentials", 1}, {"confirmations", 4},
	{"dashboards", 4}, {"profile_preferences", 1}, {"independent_tests", 1}, {"captures", 1}}

// grantTables give access to a vehicle or an account. A row that the target has from before the copy would open the
// copied history without its password, so the target must not have any.
var grantTables = []string{"sessions", "setup_codes", "account_sessions", "account_codes"}

// CopiedTable counts the rows of the source, those that the copy inserts, and those that the target already had.
// Digest is the SHA-256 of the keys and the binary columns as read back from the target, Bytes the size of these
// columns.
type CopiedTable struct {
	Name                    string
	Source, Copied, Present int
	Bytes                   int64
	Digest                  string
}

type Copy struct {
	Summary Summary
	Tables  []CopiedTable
}

// CopyToPostgres copies the SQLite database in dir into the database that dsn names, in one transaction. It reads
// every row back and compares it. Without apply it rolls everything back. An interruption leaves nothing in the
// target, so the same call can run again. A target with equal data stays as it is. Any other data is ErrConflict.
func CopyToPostgres(ctx context.Context, dir, dsn string, apply bool) (Copy, error) {
	source := filepath.Join(dir, databaseFile)
	unchanged, stop, err := watch(ctx, source)
	if err != nil {
		return Copy{}, err
	}
	defer stop()
	db, err := connectPostgres(ctx, dsn)
	if err != nil {
		return Copy{}, err
	}
	defer func() { _ = db.Close() }()
	var out Copy
	out.Summary, err = rehearse(ctx, source, dir, func(file string) error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if out.Tables, err = copyAll(ctx, file, tx); err != nil {
			return err
		}
		if err = unchanged(); err != nil || !apply {
			return err
		}
		if err = tx.Commit(); err != nil {
			return fmt.Errorf("the server did not confirm the end of the copy, repeat it to check the target: %w", err)
		}
		return nil
	})
	return out, err
}

// watch opens the source read-only. The first function returns an error after another process has written to it.
func watch(ctx context.Context, file string) (func() error, func(), error) {
	db, err := openReadOnly(file)
	if err != nil {
		return nil, nil, err
	}
	db.SetMaxOpenConns(1)
	version := func() (n int64, err error) {
		err = db.QueryRowContext(ctx, "PRAGMA data_version").Scan(&n)
		return n, err
	}
	first, err := version()
	if err != nil {
		return nil, nil, errors.Join(errors.New("cannot read the source database"), db.Close())
	}
	return func() error {
		now, err := version()
		if err == nil && now != first {
			err = errors.New("the source changed during the copy, stop the server first")
		}
		return err
	}, func() { _ = db.Close() }, nil
}

func copyAll(ctx context.Context, file string, tx *sql.Tx) ([]CopiedTable, error) {
	src, err := openReadOnly(file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()
	if err = complete(ctx, src); err != nil {
		return nil, err
	}
	if err = upgradePostgres(ctx, tx); err != nil {
		return nil, err
	}
	if err = grantless(ctx, tx); err != nil {
		return nil, err
	}
	counts, fill := make([]int, len(copiedTables)), true
	for i, t := range copiedTables {
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM "+t.name).Scan(&counts[i]); err != nil {
			return nil, err
		}
		fill = fill && counts[i] == 0
	}
	out := make([]CopiedTable, len(copiedTables))
	for i, t := range copiedTables {
		if out[i], err = t.copy(ctx, src, tx, fill); err != nil {
			return nil, fmt.Errorf("table %s: %w", t.name, err)
		}
		if !fill && counts[i] != out[i].Source {
			return nil, fmt.Errorf("table %s: %w", t.name, ErrConflict)
		}
	}
	return out, nil
}

func grantless(ctx context.Context, tx *sql.Tx) error {
	for _, name := range grantTables {
		var used bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+name+")").Scan(&used); err != nil {
			return err
		}
		if used {
			return fmt.Errorf("table %s: %w", name, ErrConflict)
		}
	}
	return nil
}

// complete finds rows without their report. SQLite does not enforce the references, PostgreSQL does.
func complete(ctx context.Context, src *sql.DB) error {
	var table string
	err := src.QueryRowContext(ctx, `SELECT "table" FROM pragma_foreign_key_check`).Scan(&table)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("table %s has rows without a report", table)
}

// copy inserts the rows of an empty target, or only compares them with one that has data.
func (t copied) copy(ctx context.Context, src *sql.DB, tx *sql.Tx, fill bool) (CopiedTable, error) {
	out := CopiedTable{Name: t.name}
	rows, err := src.QueryContext(ctx, "SELECT * FROM "+t.name+" ORDER BY "+"1,2,3,4"[:2*t.keys-1])
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		return out, err
	}
	insert := "INSERT INTO " + t.name + "(" + strings.Join(columns, ",") + ") VALUES(?" +
		strings.Repeat(",?", len(columns)-1) + ")"
	read := "SELECT " + strings.Join(columns, ",") + " FROM " + t.name + " WHERE " +
		strings.Join(columns[:t.keys], "=? AND ") + "=?"
	sum := sha256.New()
	for rows.Next() {
		want, err := values(rows, len(columns))
		if err != nil {
			return out, err
		}
		if fill {
			if _, err = tx.ExecContext(ctx, insert, want...); err != nil {
				return out, err
			}
			out.Copied++
		} else {
			out.Present++
		}
		out.Source++
		got, err := values(tx.QueryRowContext(ctx, read, want[:t.keys]...), len(columns))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		if !equal(got, want) {
			return out, mismatch(fill)
		}
		out.Bytes += digestRow(sum, got, t.keys)
	}
	out.Digest = hex.EncodeToString(sum.Sum(nil))
	return out, rows.Err()
}

func mismatch(fill bool) error {
	if fill {
		return errors.New("the target returned another value than the source has")
	}
	return ErrConflict
}

func values(row scanner, n int) ([]any, error) {
	out, dest := make([]any, n), make([]any, n)
	for i := range out {
		dest[i] = &out[i]
	}
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	for i, v := range out {
		// An empty value differs from NULL.
		if b, ok := v.([]byte); ok && b == nil {
			out[i] = []byte{}
		}
	}
	return out, nil
}

func equal(a, b []any) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, binary := a[i].([]byte)
		y, both := b[i].([]byte)
		if binary != both || binary && !bytes.Equal(x, y) || !binary && a[i] != b[i] {
			return false
		}
	}
	return true
}

// digestRow adds the key and the binary columns with their lengths, and returns the size of the binary columns.
func digestRow(sum hash.Hash, row []any, keys int) int64 {
	var size int64
	for i, v := range row {
		data, ok := v.([]byte)
		if !ok && i >= keys {
			continue
		}
		if !ok {
			data = fmt.Append(nil, v)
		} else {
			size += int64(len(data))
		}
		sum.Write(binary.BigEndian.AppendUint64(nil, uint64(len(data))))
		sum.Write(data)
	}
	return size
}
