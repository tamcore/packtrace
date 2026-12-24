package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// ErrStale reports that the entry changed after the form was opened.
var ErrStale = errors.New("the entry changed")

// TestEntry is a stored independent test. Every change increases Revision.
type TestEntry struct {
	ID       string
	Revision int
	battery.IndependentTest
}

func encodeTest(t battery.IndependentTest) (string, error) {
	if err := t.Check(); err != nil {
		return "", err
	}
	data, err := json.Marshal(t)
	return string(data), err
}

func decodeTest(data []byte) (battery.IndependentTest, error) {
	var t battery.IndependentTest
	if err := json.Unmarshal(data, &t); err != nil {
		return t, err
	}
	return t, t.Check()
}

func testEntry(row scanner) (TestEntry, error) {
	var e TestEntry
	var data []byte
	err := row.Scan(&e.ID, &e.Revision, &data)
	if err == nil {
		e.IndependentTest, err = decodeTest(data)
	}
	return e, err
}

// AddTest stores an independent test for the full VIN of v while token is a live session of v.
func (s *Store) AddTest(ctx context.Context, token string, v Vehicle, now time.Time,
	t battery.IndependentTest) (string, error) {
	data, err := encodeTest(t)
	if err != nil {
		return "", err
	}
	id := randomID()
	return id, s.inSession(ctx, token, v, now, func(tx *sql.Tx) error {
		if err := refuseOther(ctx, tx, v); err != nil {
			return err
		}
		const q = "INSERT INTO independent_tests(vehicle,owner,id,created,revision,data) VALUES(?,?,?,?,1,?)"
		_, err := tx.ExecContext(ctx, q, rowsOf(v, id, now.UnixNano(), data)...)
		return err
	})
}

var randomForm = regexp.MustCompile(`^[0-9a-f]{48}$`)

// checkRandomID returns sql.ErrNoRows, as for an unknown one, if id cannot come from randomID. PostgreSQL refuses a NUL
// and invalid UTF-8 in a text.
func checkRandomID(id string) error {
	if !randomForm.MatchString(id) {
		return sql.ErrNoRows
	}
	return nil
}

const oneTest = "SELECT id,revision,data FROM independent_tests" + ofVehicle + " AND id=?"

func (s *Store) Test(ctx context.Context, v Vehicle, id string) (TestEntry, error) {
	if err := checkRandomID(id); err != nil {
		return TestEntry{}, err
	}
	return testEntry(s.db.QueryRowContext(ctx, oneTest, rowsOf(v, id)...))
}

// Tests returns the entries of one vehicle in the order of their test dates, oldest first.
func (s *Store) Tests(ctx context.Context, v Vehicle) ([]TestEntry, error) {
	const q = "SELECT id,revision,data FROM independent_tests" + ofVehicle + " ORDER BY created,id"
	rows, err := s.db.QueryContext(ctx, q, rowsOf(v)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []TestEntry
	for rows.Next() {
		e, err := testEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b TestEntry) int { return strings.Compare(a.Date, b.Date) })
	return out, rows.Err()
}

// UpdateTest replaces an entry only while it still has the given revision and token is a live session of v.
func (s *Store) UpdateTest(ctx context.Context, token string, v Vehicle, now time.Time, id string, revision int,
	t battery.IndependentTest) error {
	data, err := encodeTest(t)
	if err != nil {
		return err
	}
	return s.inSession(ctx, token, v, now, func(tx *sql.Tx) error {
		if err := checkRandomID(id); err != nil {
			return err
		}
		const q = "UPDATE independent_tests SET data=?,revision=revision+1" + ofVehicle + " AND id=? AND revision=?"
		res, err := tx.ExecContext(ctx, q, append([]any{data}, rowsOf(v, id, revision)...)...)
		return changed(ctx, tx, v, id, res, err)
	})
}

// RemoveTest deletes an entry only while it still has the given revision and token is a live session of v.
func (s *Store) RemoveTest(ctx context.Context, token string, v Vehicle, now time.Time, id string,
	revision int) error {
	err := s.inSession(ctx, token, v, now, func(tx *sql.Tx) error {
		if err := checkRandomID(id); err != nil {
			return err
		}
		const q = "DELETE FROM independent_tests" + ofVehicle + " AND id=? AND revision=?"
		res, err := tx.ExecContext(ctx, q, rowsOf(v, id, revision)...)
		return changed(ctx, tx, v, id, res, err)
	})
	if err != nil {
		return err
	}
	return s.checkpoint(ctx)
}

// changed tells a missing entry (sql.ErrNoRows) from an entry with another revision (ErrStale).
func changed(ctx context.Context, tx *sql.Tx, v Vehicle, id string, res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	if _, err = testEntry(tx.QueryRowContext(ctx, oneTest, rowsOf(v, id)...)); err != nil {
		return err
	}
	return ErrStale
}

// RemoveTests is for the operator, who has no session. It counts the entries of exactly this vehicle
// and, with apply, deletes them.
func (s *Store) RemoveTests(ctx context.Context, v Vehicle, apply bool) (int64, error) {
	if !apply {
		var n int64
		err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM independent_tests"+ofVehicle, rowsOf(v)...).Scan(&n)
		return n, err
	}
	return s.clear(ctx, v, "DELETE FROM independent_tests"+ofVehicle)
}

// clear runs a deletion with ofVehicle for the operator and returns the number of rows.
func (s *Store) clear(ctx context.Context, v Vehicle, statement string) (n int64, err error) {
	err = s.exclusive(ctx, v.lock(), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, statement, rowsOf(v)...)
		if err == nil {
			n, err = res.RowsAffected()
		}
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, s.checkpoint(ctx)
}

// readableTests counts and decodes the independent tests of a database copy.
func readableTests(ctx context.Context, db *sql.DB, sum *Summary) error {
	rows, err := db.QueryContext(ctx, "SELECT data FROM independent_tests")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var data []byte
		if err = rows.Scan(&data); err != nil {
			return err
		}
		if _, err = decodeTest(data); err != nil {
			return errors.New("a stored independent test is malformed")
		}
		sum.Tests++
	}
	return rows.Err()
}
