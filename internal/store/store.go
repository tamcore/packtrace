// Package store archives reports and exact input bytes. A VIN gives no access.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/version"
	"modernc.org/sqlite"
)

var (
	//go:embed 001.sql
	original string
	//go:embed 002.sql
	credentials string
	//go:embed 003.sql
	confirmations string
	//go:embed 004.sql
	sessionVIN string
	//go:embed 005.sql
	names string
	//go:embed 006.sql
	expiry string
	//go:embed 007.sql
	dashboards string
	//go:embed 008.sql
	profiles string
	//go:embed 009.sql
	independentTests string
	//go:embed 010.sql
	captures string
	//go:embed 011.sql
	accounts string
	//go:embed 012.sql
	summaries string
	//go:embed 013.sql
	onlyAccounts string
	//go:embed 014.sql
	passkeys   string
	migrations = []string{original, credentials, confirmations, sessionVIN, names, expiry, dashboards, profiles,
		independentTests, captures, accounts, summaries, onlyAccounts, passkeys}
)

type Entry struct {
	ID, Alias, Engine, Name string
	Created                 time.Time
	// Expired marks a report whose original inputs were removed, so it cannot be recalculated.
	Expired bool
	// Profile is the snapshot from the import. It is independent of the current preference and registry.
	Profile battery.Profile
	// Corrected is the capture date that the user entered as time.DateOnly, or empty.
	Corrected string
	battery.Report
}

// Label is the owner's name for the report, or the generic report kind when unnamed.
func (e Entry) Label() string {
	if e.Name != "" {
		return e.Name
	}
	return e.Kind
}

// Release and Commit name the build that made the analysis.
func (e Entry) Release() string {
	release, _, _ := strings.Cut(e.Engine, "@")
	return release
}

func (e Entry) Commit() string {
	_, commit, _ := strings.Cut(e.Engine, "@")
	return commit
}

// Validation adds the stored profile to the limits of the analysis.
func (e Entry) Validation() []battery.Line {
	return append([]battery.Line{e.Profile.Line()}, e.Report.Validation(e.Profile)...)
}

// Headline, Summary and Quality use the stored profile, never the current registry or preference.
func (e Entry) Headline() []battery.Line { return e.Report.Headline(e.Profile) }

func (e Entry) Summary() []string { return e.Report.Summary(e.Profile) }

func (e Entry) Quality() []battery.Finding { return e.Report.Quality(e.Profile) }

func (e Entry) Date() string { return e.Created.UTC().Format("02 Jan 2006 15:04 UTC") }

// When describes the capture time in the words of the trend.
func (e Entry) When() string { return battery.Sample{Corrected: e.Corrected, Report: e.Report}.When() }

type Store struct {
	db reader
	backend
}

const databaseFile = "packtrace.db"

// A container can have no writable directory for temporary files, so SQLite keeps them in memory on every connection.
func init() {
	sqlite.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, _ string) error {
		_, err := conn.ExecContext(context.Background(), "PRAGMA temp_store=MEMORY", nil)
		return err
	})
}

const dsnOptions = "_pragma=busy_timeout(%d)&_pragma=journal_mode(WAL)&_pragma=secure_delete(on)" +
	"&_pragma=foreign_keys(on)&_txlock=immediate"

// Exists reports whether dir has a database. It is also true if nobody can tell, so that Open names the failure.
func Exists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, databaseFile))
	return !errors.Is(err, os.ErrNotExist)
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	name, err := filepath.Abs(filepath.Join(dir, databaseFile))
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	if err = os.Chmod(name, 0600); err != nil {
		return nil, err
	}
	dsn := url.URL{Scheme: "file", Path: name, RawQuery: fmt.Sprintf(dsnOptions, busyTimeout)}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{reader{db}, sqliteBackend{name, new(sync.Once)}}, nil
}

var errVersion = errors.New("unsupported schema version")

func migrate(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&n); err != nil {
		return err
	}
	if n < 0 || n > len(migrations) {
		return errVersion
	}
	for i, m := range migrations[n:] {
		if err = refuseOldData(context.Background(), tx, n+i+1); err != nil {
			return err
		}
		if _, err = tx.Exec(m); err != nil {
			return err
		}
		if err = addSummaries(context.Background(), tx, n+i+1); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Close() error { return s.db.pool.Close() }

// Vehicle is the car of an account or a VIN history. A VIN history has no Owner, and its Key is the digest of the VIN.
type Vehicle struct {
	Key, Suffix, Owner string
	// Name and Number tell the vehicles of an account apart. The name is optional.
	Name   string
	Number int
}

func VehicleFor(input string) (Vehicle, bool) {
	vin := strings.ToUpper(strings.TrimSpace(input))
	ok, _ := regexp.MatchString(`^[A-HJ-NPR-Z0-9]{17}$`, vin)
	if !ok {
		return Vehicle{}, false
	}
	return Vehicle{Key: digest("vehicle:" + vin), Suffix: vin[13:]}, true
}

func digest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func randomID() string {
	var buf [24]byte
	rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}

// SessionEnd returns when a valid session expires.
func (s *Store) SessionEnd(ctx context.Context, token string, now time.Time) (time.Time, error) {
	var end int64
	current := clock(now)
	const query = "SELECT expires FROM account_sessions WHERE digest=?"
	err := s.db.QueryRowContext(ctx, query, digest(token)).Scan(&end)
	if err == nil && end <= current().Unix() {
		err = sql.ErrNoRows
	}
	return time.Unix(end, 0), err
}

// Save writes the analysis, its profile, ordered source blobs and optional name in one transaction. Requests of
// users go through Import, which also checks the session.
func (s *Store) Save(ctx context.Context, v Vehicle, now time.Time, r battery.Report, p battery.Profile,
	raw []string, name string) (string, error) {
	id := newReportID()
	return id, s.exclusive(ctx, v.lock(), func(tx *sql.Tx) error { return insert(ctx, tx, id, v, now, r, p, raw, name) })
}

func insert(ctx context.Context, tx *sql.Tx, id string, v Vehicle, now time.Time, r battery.Report, p battery.Profile,
	raw []string, name string) error {
	if v.Key == "" || len(raw) < 1 || len(raw) > 2 {
		return errors.New("missing vehicle or invalid source count")
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	profile, err := encodeProfile(p)
	if err != nil {
		return err
	}
	var second []byte
	if len(raw) == 2 {
		second = []byte(raw[1])
	}
	if err = refuseOther(ctx, tx, v); err != nil {
		return err
	}
	const query = `INSERT INTO reports(id,owner,vehicle,created,result,engine,first_export,second_export,name,profile)
VALUES(?,?,?,?,?,?,?,?,?,?)`
	_, err = tx.ExecContext(ctx, query, id, nullable(v.Owner), v.Key, now.UnixNano(), data, build(), []byte(raw[0]),
		second, nullable(name), profile)
	if err != nil {
		return err
	}
	return summarize(ctx, tx, id, r)
}

func build() string { return version.Version + "@" + version.Commit }

const entryFields = "id,created,result,engine,name,inputs_expired IS NOT NULL,profile," +
	"(SELECT captured FROM captures c WHERE c.report=reports.id AND c.owner IS NOT DISTINCT FROM reports.owner)"

type scanner interface{ Scan(...any) error }

// saved is a row whose JSON is not decoded yet. A query over many reports closes its rows first, because SQLite has
// only one connection.
type saved struct {
	Entry
	result, profile []byte
}

func (s saved) decode() (Entry, error) {
	if err := json.Unmarshal(s.profile, &s.Profile); err != nil {
		return s.Entry, err
	}
	err := json.Unmarshal(s.result, &s.Report)
	return s.Entry, err
}

func entry(row scanner, v Vehicle, more ...any) (Entry, error) {
	e, err := scan(row, v, more...)
	if err != nil {
		return e.Entry, err
	}
	return e.decode()
}

func scan(row scanner, v Vehicle, more ...any) (saved, error) {
	var e saved
	var created int64
	var name, corrected sql.NullString
	dest := make([]any, 0, 8+len(more))
	dest = append(dest, &e.ID, &created, &e.result, &e.Engine, &name, &e.Expired, &e.profile, &corrected)
	if err := row.Scan(append(dest, more...)...); err != nil {
		return e, err
	}
	e.Name, e.Corrected = name.String, corrected.String
	e.Created = time.Unix(0, created).UTC()
	if e.Alias = "VIN ending " + v.Suffix; v.Public() {
		e.Alias = "Public report"
	}
	return e, nil
}

// Get avoids loading large input blobs unless the user requests recalculation.
func (s *Store) Get(ctx context.Context, v Vehicle, id string, raw bool) (Entry, []string, error) {
	const fields = "SELECT " + entryFields
	const where = " FROM reports" + ofVehicle + " AND id=?"
	if err := checkUUID(id); err != nil {
		return Entry{}, nil, err
	}
	if !raw {
		e, err := entry(s.db.QueryRowContext(ctx, fields+where, rowsOf(v, id)...), v)
		return e, nil, err
	}
	var a, b []byte
	const inputs = ",first_export,second_export"
	e, err := entry(s.db.QueryRowContext(ctx, fields+inputs+where, rowsOf(v, id)...), v, &a, &b)
	if err == nil && e.Expired {
		return e, nil, ErrExpired
	}
	files := []string{string(a)}
	if b != nil {
		files = append(files, string(b))
	}
	return e, files, err
}
