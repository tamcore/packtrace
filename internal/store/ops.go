package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrExpired reports that the original inputs of a kept report were removed.
var ErrExpired = errors.New("original inputs were removed")

// Scope selects what Remove deletes: the whole report or only its original inputs.
type Scope string

const (
	ScopeReport  Scope = "report"
	ScopeSources Scope = "sources"
)

// Bucket summarizes reports by import age.
type Bucket struct {
	Label                   string
	Reports, WithInputs     int
	InputBytes, ResultBytes int64
}

const (
	day         = 24 * time.Hour
	inputSize   = "length(first_export)+coalesce(length(second_export),0)"
	clearInputs = "first_export=?,second_export=NULL,inputs_expired=?"
)

func (s *Store) Stats(ctx context.Context, now time.Time) ([]Bucket, error) {
	out := []Bucket{{Label: "under 30 days"}, {Label: "30 to 90 days"}, {Label: "90 to 365 days"},
		{Label: "over 365 days"}}
	const q = `SELECT CASE WHEN created>=? THEN 0 WHEN created>=? THEN 1 WHEN created>=? THEN 2 ELSE 3 END AS b,
count(*),count(*)-count(inputs_expired),sum(` + inputSize + `),sum(length(result)) FROM reports GROUP BY b`
	rows, err := s.db.QueryContext(ctx, q, now.Add(-30*day).UnixNano(), now.Add(-90*day).UnixNano(),
		now.Add(-365*day).UnixNano())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var i int
		var b Bucket
		if err = rows.Scan(&i, &b.Reports, &b.WithInputs, &b.InputBytes, &b.ResultBytes); err != nil {
			return nil, err
		}
		b.Label = out[i].Label
		out[i] = b
	}
	return out, rows.Err()
}

// Expire removes the original inputs of reports imported before the cutoff. Reports stay readable.
func (s *Store) Expire(ctx context.Context, before time.Time, apply bool) (int, int64, error) {
	const where = " WHERE created<? AND inputs_expired IS NULL"
	var n int
	var size int64
	err := s.exclusive(ctx, everything, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT count(*),coalesce(sum("+inputSize+"),0) FROM reports"+where,
			before.UnixNano()).Scan(&n, &size)
		if err != nil || !apply || n == 0 {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE reports SET "+clearInputs+where, []byte{}, time.Now().UnixNano(),
			before.UnixNano())
		return err
	})
	if err != nil {
		return 0, 0, err
	}
	if !apply || n == 0 {
		return n, size, nil
	}
	return n, size, s.checkpoint(ctx)
}

// Remove deletes one report or its inputs for exactly this vehicle. It returns the input bytes involved.
func (s *Store) Remove(ctx context.Context, v Vehicle, id string, scope Scope, apply bool) (int64, error) {
	if scope != ScopeReport && scope != ScopeSources {
		return 0, errors.New("unknown scope")
	}
	var size int64
	err := s.exclusive(ctx, v.Key, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT "+inputSize+" FROM reports WHERE vehicle=? AND id=?", v.Key, id).
			Scan(&size)
		if err != nil || !apply {
			return err
		}
		if scope == ScopeReport {
			return removeReport(ctx, tx, v, id)
		}
		_, err = tx.ExecContext(ctx, "UPDATE reports SET "+clearInputs+" WHERE vehicle=? AND id=?",
			[]byte{}, time.Now().UnixNano(), v.Key, id)
		return err
	})
	if err != nil {
		return 0, err
	}
	if !apply {
		return size, nil
	}
	return size, s.checkpoint(ctx)
}

// removeReport deletes a report with everything that a user added to it. The remembered
// profile goes with the last report, so that nothing about the vehicle model stays behind.
func removeReport(ctx context.Context, tx *sql.Tx, v Vehicle, id string) error {
	for _, table := range []string{"confirmations", "dashboards", "captures"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE report=?", id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM reports WHERE vehicle=? AND id=?", v.Key, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM profile_preferences WHERE vehicle=?1
AND NOT EXISTS (SELECT 1 FROM reports WHERE vehicle=?1)`, v.Key)
	return err
}

// checkpoint completes a deletion outside its transaction.
func (s *Store) checkpoint(ctx context.Context) error { return s.flush(ctx, s.db.pool) }
