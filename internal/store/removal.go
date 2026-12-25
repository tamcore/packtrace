package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrFilled reports that a vehicle still has reports or independent tests.
var ErrFilled = errors.New("the vehicle has reports or independent tests")

// RemoveReport deletes a report of an account with its files and all that the user added to it. It finds nothing in a
// VIN history, because everyone who knows the VIN of an unprotected vehicle can have a session.
func (s *Store) RemoveReport(ctx context.Context, token string, v Vehicle, now time.Time, id string) error {
	if v.Owner == "" {
		return sql.ErrNoRows
	}
	if err := checkUUID(id); err != nil {
		return err
	}
	err := s.inSession(ctx, token, v, now, func(tx *sql.Tx) error {
		var known int
		const query = "SELECT 1 FROM reports" + ofVehicle + " AND id=?"
		if err := tx.QueryRowContext(ctx, query, rowsOf(v, id)...).Scan(&known); err != nil {
			return err
		}
		return removeReport(ctx, tx, v, id)
	})
	if err != nil {
		return err
	}
	return s.checkpoint(ctx)
}

const countContents = "SELECT (SELECT count(*) FROM reports" + ofVehicle + ")," +
	"(SELECT count(*) FROM independent_tests" + ofVehicle + ")"

func scanContents(row scanner) (reports, tests int, err error) {
	err = row.Scan(&reports, &tests)
	return reports, tests, err
}

// Contents counts the reports and the independent tests of a vehicle.
func (s *Store) Contents(ctx context.Context, v Vehicle) (reports, tests int, err error) {
	return scanContents(s.db.QueryRowContext(ctx, countContents, rowsOf(v, rowsOf(v)...)...))
}

// RemoveVehicle deletes a vehicle of an account that has no reports and no independent tests, with its name and its
// remembered profile. Its number is never given again.
func (s *Store) RemoveVehicle(ctx context.Context, token string, v Vehicle, now time.Time) error {
	if v.Owner == "" {
		return sql.ErrNoRows
	}
	err := s.inSession(ctx, token, v, now, func(tx *sql.Tx) error {
		reports, tests, err := scanContents(tx.QueryRowContext(ctx, countContents, rowsOf(v, rowsOf(v)...)...))
		if err != nil {
			return err
		}
		if reports+tests > 0 {
			return ErrFilled
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM profile_preferences"+ofVehicle, rowsOf(v)...); err != nil {
			return err
		}
		return found(tx.ExecContext(ctx, "DELETE FROM vehicles WHERE id=? AND owner=?", v.Key, v.Owner))
	})
	if err != nil {
		return err
	}
	return s.checkpoint(ctx)
}
