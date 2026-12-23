package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// testSchema is the first schema version with independent tests.
const testSchema = 9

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

// AddTest stores an independent test for the full VIN of v.
func (s *Store) AddTest(ctx context.Context, v Vehicle, t battery.IndependentTest, now time.Time) (string, error) {
	if v.Key == "" {
		return "", errors.New("missing vehicle")
	}
	data, err := encodeTest(t)
	if err != nil {
		return "", err
	}
	id := randomID()
	_, err = s.db.ExecContext(ctx, "INSERT INTO independent_tests VALUES(?,?,?,1,?)", id, v.Key, now.UnixNano(), data)
	return id, err
}

func (s *Store) Test(ctx context.Context, v Vehicle, id string) (TestEntry, error) {
	const q = "SELECT id,revision,data FROM independent_tests WHERE vehicle=? AND id=?"
	return testEntry(s.db.QueryRowContext(ctx, q, v.Key, id))
}

// Tests returns the entries of one vehicle in the order of their test dates, oldest first.
func (s *Store) Tests(ctx context.Context, v Vehicle) ([]TestEntry, error) {
	const q = `SELECT id,revision,data FROM independent_tests WHERE vehicle=?
ORDER BY json_extract(data,'$.Date'),created`
	rows, err := s.db.QueryContext(ctx, q, v.Key)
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
	return out, rows.Err()
}

// UpdateTest replaces an entry only while it still has the given revision.
func (s *Store) UpdateTest(ctx context.Context, v Vehicle, id string, revision int, t battery.IndependentTest) error {
	data, err := encodeTest(t)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE independent_tests SET data=?,revision=revision+1
WHERE vehicle=? AND id=? AND revision=?`, data, v.Key, id, revision)
	return s.changed(ctx, v, id, res, err)
}

// RemoveTest deletes an entry only while it still has the given revision.
func (s *Store) RemoveTest(ctx context.Context, v Vehicle, id string, revision int) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM independent_tests WHERE vehicle=? AND id=? AND revision=?", v.Key,
		id, revision)
	if err = s.changed(ctx, v, id, res, err); err != nil {
		return err
	}
	return s.checkpoint(ctx)
}

// changed tells a missing entry (sql.ErrNoRows) from an entry with another revision (ErrStale).
func (s *Store) changed(ctx context.Context, v Vehicle, id string, res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	if _, err = s.Test(ctx, v, id); err != nil {
		return err
	}
	return ErrStale
}

// RemoveTests counts the entries of exactly this vehicle and, with apply, deletes them.
func (s *Store) RemoveTests(ctx context.Context, v Vehicle, apply bool) (int64, error) {
	if !apply {
		var n int64
		err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM independent_tests WHERE vehicle=?", v.Key).Scan(&n)
		return n, err
	}
	res, err := s.db.ExecContext(ctx, "DELETE FROM independent_tests WHERE vehicle=?", v.Key)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return n, errors.Join(err, s.checkpoint(ctx))
}

// readableTests counts and decodes the independent tests of a database copy.
func readableTests(ctx context.Context, db *sql.DB, sum *Summary) error {
	if sum.Version < testSchema {
		return nil
	}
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
