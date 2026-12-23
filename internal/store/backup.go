package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"github.com/tamcore/packtrace/internal/battery"
	"modernc.org/sqlite"
)

// Summary describes a verified database copy. Changed counts sampled reports that this build analyzes differently.
type Summary struct{ Version, Reports, Recalculated, Changed int }

const sample = 3

// Backup writes a consistent snapshot, including committed WAL frames, to a new file and verifies it.
func (s *Store) Backup(ctx context.Context, path string) (Summary, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return Summary{}, err
	}
	if err = f.Close(); err != nil {
		return Summary{}, err
	}
	var sum Summary
	if _, err = s.db.ExecContext(ctx, "VACUUM INTO ?", path); err == nil {
		sum, err = Verify(ctx, path)
	}
	if err != nil {
		return sum, errors.Join(err, os.Remove(path))
	}
	return sum, nil
}

func fileDSN(path, query string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return (&url.URL{Scheme: "file", Path: abs, RawQuery: query}).String(), nil
}

// Verify checks integrity and schema version and recalculates recent reports from their stored inputs.
func Verify(ctx context.Context, path string) (Summary, error) {
	dsn, err := fileDSN(path, "mode=ro")
	if err != nil {
		return Summary{}, err
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return Summary{}, err
	}
	defer func() { _ = db.Close() }()
	return check(ctx, db)
}

func check(ctx context.Context, db *sql.DB) (Summary, error) {
	var sum Summary
	var result string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil {
		return sum, err
	}
	if result != "ok" {
		return sum, errors.New("integrity check failed")
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&sum.Version); err != nil {
		return sum, err
	}
	if sum.Version < 1 || sum.Version > len(migrations) {
		return sum, errors.New("unsupported schema version")
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM reports").Scan(&sum.Reports); err != nil {
		return sum, err
	}
	err := recalculate(ctx, db, &sum)
	return sum, err
}

// recalculate demands the stored kind only from this build. Another engine version may legitimately differ.
func recalculate(ctx context.Context, db *sql.DB, sum *Summary) error {
	const q = `SELECT result,engine,first_export,second_export FROM reports WHERE length(first_export)>0
ORDER BY created DESC LIMIT ?`
	rows, err := db.QueryContext(ctx, q, sample)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var data, a, b []byte
		var engine string
		if err = rows.Scan(&data, &engine, &a, &b); err != nil {
			return err
		}
		err = reproduce(data, a, b)
		switch {
		case err == nil:
			sum.Recalculated++
		case engine == build():
			return err
		default:
			sum.Changed++
		}
	}
	return rows.Err()
}

func reproduce(data, a, b []byte) error {
	var stored battery.Report
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}
	files := []string{string(a)}
	if b != nil {
		files = append(files, string(b))
	}
	r, err := battery.Analyze(files)
	if err != nil {
		return fmt.Errorf("recalculation failed: %w", err)
	}
	if r.Kind != stored.Kind {
		return errors.New("recalculation changed the report kind")
	}
	return nil
}

type restorer interface {
	NewRestore(string) (*sqlite.Backup, error)
}

// Restore verifies a backup, copies it over the live database with SQLite locking and verifies the result.
func (s *Store) Restore(ctx context.Context, path string) (Summary, error) {
	if _, err := Verify(ctx, path); err != nil {
		return Summary{}, err
	}
	dsn, err := fileDSN(path, "mode=ro")
	if err != nil {
		return Summary{}, err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return Summary{}, err
	}
	err = conn.Raw(func(dc any) error {
		r, ok := dc.(restorer)
		if !ok {
			return errors.New("driver cannot restore")
		}
		b, err := r.NewRestore(dsn)
		if err != nil {
			return err
		}
		_, err = b.Step(-1)
		return errors.Join(err, b.Finish())
	})
	if err = errors.Join(err, conn.Close()); err != nil {
		return Summary{}, err
	}
	if err = migrate(s.db); err != nil {
		return Summary{}, err
	}
	return check(ctx, s.db)
}
