package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"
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

// Stats adds up in the application. A GROUP BY makes SQLite sort complete reports with their sources.
func (s *Store) Stats(ctx context.Context, now time.Time) ([]Bucket, error) {
	out := []Bucket{{Label: "under 30 days"}, {Label: "30 to 90 days"}, {Label: "90 to 365 days"},
		{Label: "over 365 days"}}
	limits := []int64{now.Add(-30 * day).UnixNano(), now.Add(-90 * day).UnixNano(), now.Add(-365 * day).UnixNano(),
		math.MinInt64}
	rows, err := s.db.QueryContext(ctx, "SELECT created,inputs_expired IS NULL,"+inputSize+",length(result) FROM reports")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var created, input, result int64
		var kept bool
		if err = rows.Scan(&created, &kept, &input, &result); err != nil {
			return nil, err
		}
		b := &out[slices.IndexFunc(limits, func(limit int64) bool { return created >= limit })]
		b.Reports, b.InputBytes, b.ResultBytes = b.Reports+1, b.InputBytes+input, b.ResultBytes+result
		if kept {
			b.WithInputs++
		}
	}
	return out, rows.Err()
}

// Expire removes the original inputs of reports imported before the cutoff. Reports stay readable.
func (s *Store) Expire(ctx context.Context, before time.Time, apply bool) (int, int64, error) {
	var ids []string
	var size int64
	err := s.exclusive(ctx, everything, func(tx *sql.Tx) error {
		var err error
		if ids, size, err = expirable(ctx, tx, before); err != nil || !apply {
			return err
		}
		// One statement for all reports makes SQLite keep every changed page until its end.
		now := time.Now().UnixNano()
		for _, id := range ids {
			if _, err = tx.ExecContext(ctx, "UPDATE reports SET "+clearInputs+" WHERE id=?", []byte{}, now, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	if !apply || len(ids) == 0 {
		return len(ids), size, nil
	}
	return len(ids), size, s.checkpoint(ctx)
}

// expirable lists the reports from before the cutoff that still have their inputs, and the size of these inputs.
func expirable(ctx context.Context, tx *sql.Tx, before time.Time) ([]string, int64, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,"+inputSize+" FROM reports WHERE created<? AND inputs_expired IS NULL",
		before.UnixNano())
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	var total int64
	for rows.Next() {
		var id string
		var size int64
		if err = rows.Scan(&id, &size); err != nil {
			return nil, 0, err
		}
		ids, total = append(ids, id), total+size
	}
	return ids, total, rows.Err()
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
