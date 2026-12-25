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
	expirable   = " WHERE created<? AND inputs_expired IS NULL"

	countExpirable = "SELECT count(*),coalesce(sum(" + inputSize + "),0) FROM reports" + expirable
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

// Expire removes the original inputs of reports imported before the cutoff. Reports stay readable. It works in steps
// that are complete in themselves. After an error, the result counts the finished steps. Another call does the rest.
func (s *Store) Expire(ctx context.Context, before time.Time, apply bool) (n int, size int64, err error) {
	if !apply {
		err = s.db.QueryRowContext(ctx, countExpirable, before.UnixNano()).Scan(&n, &size)
		return n, size, err
	}
	for {
		var reports int
		var inputs int64
		err = s.exclusive(ctx, everything, func(tx *sql.Tx) (err error) {
			reports, inputs, err = s.expire(ctx, tx, before.UnixNano(), time.Now().UnixNano())
			return err
		})
		if err == nil {
			n, size = n+reports, size+inputs
		}
		// Also after an error, so that a full volume gets its space back. Another step needs an empty log.
		flushed := s.flush(ctx, s.db.pool)
		if reports == 0 && errors.Is(flushed, ErrLogInUse) {
			flushed = nil
		}
		if err = errors.Join(err, flushed); err != nil || reports == 0 {
			return n, size, err
		}
	}
}

// Remove deletes one report or its inputs for exactly this vehicle. It returns the input bytes involved.
func (s *Store) Remove(ctx context.Context, v Vehicle, id string, scope Scope, apply bool) (int64, error) {
	if scope != ScopeReport && scope != ScopeSources {
		return 0, errors.New("unknown scope")
	}
	if err := checkUUID(id); err != nil {
		return 0, err
	}
	var size int64
	err := s.exclusive(ctx, v.lock(), func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, "SELECT "+inputSize+" FROM reports"+ofVehicle+" AND id=?", rowsOf(v, id)...).
			Scan(&size)
		if err != nil || !apply {
			return err
		}
		if scope == ScopeReport {
			return removeReport(ctx, tx, v, id)
		}
		_, err = tx.ExecContext(ctx, "UPDATE reports SET "+clearInputs+ofVehicle+" AND id=?",
			append([]any{[]byte{}, time.Now().UnixNano()}, rowsOf(v, id)...)...)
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
	for _, table := range entryTables {
		query := "DELETE FROM " + table + " WHERE report=? AND owner IS NOT DISTINCT FROM ?"
		if _, err := tx.ExecContext(ctx, query, id, nullable(v.Owner)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM reports"+ofVehicle+" AND id=?", rowsOf(v, id)...); err != nil {
		return err
	}
	return forgetEmpty(ctx, tx, v)
}

// forgetEmpty deletes the remembered profile of a vehicle without reports.
func forgetEmpty(ctx context.Context, tx *sql.Tx, v Vehicle) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM profile_preferences WHERE vehicle=?1 AND owner IS NOT DISTINCT FROM ?2
AND NOT EXISTS (SELECT 1 FROM reports WHERE vehicle=?1 AND owner IS NOT DISTINCT FROM ?2)`, rowsOf(v)...)
	return err
}

// checkpoint completes a deletion outside its transaction.
func (s *Store) checkpoint(ctx context.Context) error {
	err := s.flush(ctx, s.db.pool)
	if errors.Is(err, ErrLogInUse) {
		return nil // the next checkpoint does it
	}
	return err
}
