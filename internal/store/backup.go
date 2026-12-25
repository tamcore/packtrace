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
	"slices"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"modernc.org/sqlite"
)

// Summary describes a verified database copy. Changed counts sampled reports that this build analyzes differently.
// Unknown counts sampled reports whose profile this build does not contain. Tests counts independent tests, Unowned the
// reports without an owner.
type Summary struct{ Version, Reports, Tests, Recalculated, Changed, Unknown, Accounts, Unowned int }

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
	if _, err = s.db.pool.ExecContext(ctx, "VACUUM INTO ?", path); err == nil {
		sum, err = Verify(ctx, path, filepath.Dir(path))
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

// Verify checks a backup and rehearses its upgrade on a private copy in dir. The backup stays unchanged.
func Verify(ctx context.Context, path, dir string) (Summary, error) {
	return rehearse(ctx, path, dir, nil)
}

// rehearse copies path into a temporary database, inspects and upgrades the copy, and hands it to use.
func rehearse(ctx context.Context, path, dir string, use func(copied string) error) (sum Summary, err error) {
	tmp, err := os.MkdirTemp(dir, "restore-*")
	if err != nil {
		return sum, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
	copied := filepath.Join(tmp, "copy.db")
	if err = copyInto(ctx, path, copied); err != nil {
		return sum, err
	}
	if sum, err = upgrade(ctx, copied); err != nil || use == nil {
		return sum, err
	}
	return sum, use(copied)
}

func openReadOnly(file string) (*sql.DB, error) {
	dsn, err := fileDSN(file, "mode=ro")
	if err != nil {
		return nil, err
	}
	return sql.Open("sqlite", dsn)
}

func copyInto(ctx context.Context, from, to string) error {
	db, err := openReadOnly(from)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "VACUUM INTO ?", to)
	return errors.Join(err, db.Close())
}

// upgrade returns the summary from before the migration, so that it names the version of the backup.
func upgrade(ctx context.Context, path string) (Summary, error) {
	dsn, err := fileDSN(path, "")
	if err != nil {
		return Summary{}, err
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return Summary{}, err
	}
	sum, err := inspect(ctx, db)
	if err == nil {
		err = migrate(db)
	}
	if err == nil {
		_, err = inspect(ctx, db)
	}
	return sum, errors.Join(err, db.Close())
}

func inspect(ctx context.Context, db *sql.DB) (Summary, error) {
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
	if err := sameSchema(ctx, db, sum.Version); err != nil || sum.Version < accountSchema {
		return sum, err // the upgrade refuses older data
	}
	if err := readableResults(ctx, db, &sum); err != nil {
		return sum, err
	}
	if err := readableTests(ctx, db, &sum); err != nil {
		return sum, err
	}
	if err := consistent(ctx, db, &sum); err != nil {
		return sum, err
	}
	err := recalculate(ctx, db, &sum)
	return sum, err
}

// sameSchema compares every table, index, trigger and view with a database built by the migrations.
func sameSchema(ctx context.Context, db *sql.DB, version int) error {
	want, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return err
	}
	defer func() { _ = want.Close() }()
	want.SetMaxOpenConns(1)
	for _, m := range migrations[:version] {
		if _, err = want.ExecContext(ctx, m); err != nil {
			return err
		}
	}
	expected, err := schema(ctx, want)
	if err != nil {
		return err
	}
	got, err := schema(ctx, db)
	if err != nil {
		return err
	}
	if !slices.Equal(got, expected) {
		return fmt.Errorf("the database does not match schema version %d", version)
	}
	return nil
}

func schema(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT type||' '||name||' '||tbl_name||' '||coalesce(sql,'')
FROM sqlite_master ORDER BY type,name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err = rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// errReportID refuses a report that no address and no command could name. PostgreSQL could not store its ID.
var errReportID = errors.New("the database has a report with an unreadable ID")

// readableResults counts the reports, checks every ID and decodes every stored result and profile, whichever version
// saved it. It compares the summaries only in the current schema, because an upgrade can write them again.
func readableResults(ctx context.Context, db *sql.DB, sum *Summary) error {
	query, current := "SELECT id,result,engine,profile,NULL,NULL,NULL,NULL FROM reports", sum.Version == len(migrations)
	if current {
		query = "SELECT r.id,r.result,r.engine,r.profile,s.engine,s.profile,s.data,s.intervals" + fromSummaries
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var data, engine, profile []byte
		var short summary
		if err = rows.Scan(&id, &data, &engine, &profile, &short.engine, &short.profile, &short.data,
			&short.intervals); err != nil {
			return err
		}
		if checkUUID(id) != nil {
			return errReportID
		}
		if _, err = decodeProfile(profile); err != nil {
			return errors.New("a stored profile is malformed")
		}
		var r battery.Report
		if err = json.Unmarshal(data, &r); err != nil {
			return errors.New("a stored result is malformed")
		}
		if current {
			if err = short.matches(r, engine, profile); err != nil {
				return err
			}
		}
		sum.Reports++
	}
	return rows.Err()
}

// recalculate demands the stored kind only from this build. Another engine version may legitimately differ.
// The inner query sorts IDs only, because the sources can be large.
func recalculate(ctx context.Context, db *sql.DB, sum *Summary) error {
	const q = "SELECT result,engine,first_export,second_export,profile" +
		" FROM reports WHERE id IN (SELECT id FROM reports WHERE length(first_export)>0 ORDER BY created DESC LIMIT ?)"
	rows, err := db.QueryContext(ctx, q, sample)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var data, a, b, profile []byte
		var engine string
		if err = rows.Scan(&data, &engine, &a, &b, &profile); err != nil {
			return err
		}
		err = reproduce(data, a, b, profile)
		switch {
		case err == nil:
			sum.Recalculated++
		case errors.Is(err, battery.ErrUnknownProfile):
			sum.Unknown++
		case engine == build():
			return err
		default:
			sum.Changed++
		}
	}
	return rows.Err()
}

func reproduce(data, a, b, profile []byte) error {
	var stored battery.Report
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}
	p, err := decodeProfile(profile)
	if err != nil {
		return err
	}
	files := []string{string(a)}
	if b != nil {
		files = append(files, string(b))
	}
	r, err := battery.Shipped.Analyze(files, p)
	if err != nil {
		return fmt.Errorf("recalculation failed: %w", err)
	}
	if r.Kind != stored.Kind {
		return errors.New("recalculation changed the report kind")
	}
	return nil
}

// OpenToRestore opens the database in dir, which the backup shall replace. If this version cannot read the database, it
// moves the files aside and returns their new name, but only after the backup has passed every check.
func OpenToRestore(ctx context.Context, dir, backup string) (*Store, string, error) {
	s, err := Open(dir)
	if !cannotRead(err) {
		return s, "", err
	}
	if _, err = Verify(ctx, backup, dir); err != nil {
		return nil, "", err
	}
	aside, err := setAside(dir)
	if err != nil {
		return nil, aside, err
	}
	s, err = Open(dir)
	return s, aside, err
}

// setAside moves the database and its log into a new directory, so that it replaces none from an earlier restore.
func setAside(dir string) (string, error) {
	kept, err := os.MkdirTemp(dir, "unreadable-"+time.Now().UTC().Format("20060102T150405Z")+"-*")
	if err != nil {
		return "", err
	}
	if err = os.Rename(filepath.Join(dir, databaseFile), filepath.Join(kept, databaseFile)); err != nil {
		return "", errors.Join(err, os.Remove(kept))
	}
	aside := filepath.Join(kept, databaseFile)
	for _, name := range []string{databaseFile + "-wal", databaseFile + "-shm"} {
		err = os.Rename(filepath.Join(dir, name), filepath.Join(kept, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return aside, err
		}
	}
	return aside, nil
}

type restorer interface {
	NewRestore(string) (*sqlite.Backup, error)
}

// Restore replaces the live database with a copy of the backup that was verified and upgraded beforehand.
func (s *Store) Restore(ctx context.Context, path string) (Summary, error) {
	var live string
	const file = "SELECT file FROM pragma_database_list WHERE name='main'"
	if err := s.db.QueryRowContext(ctx, file).Scan(&live); err != nil {
		return Summary{}, err
	}
	return rehearse(ctx, path, filepath.Dir(live), func(copied string) error {
		if err := endAccountSessions(ctx, copied); err != nil {
			return err
		}
		if err := s.replace(ctx, copied); err != nil {
			return err
		}
		// After the replacement, an interrupt must not report a failure.
		_, err := inspect(context.WithoutCancel(ctx), s.db.pool)
		return err
	})
}

func (s *Store) replace(ctx context.Context, path string) error {
	dsn, err := fileDSN(path, "mode=ro")
	if err != nil {
		return err
	}
	conn, err := s.db.pool.Conn(ctx)
	if err != nil {
		return err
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
	return errors.Join(err, conn.Close())
}
