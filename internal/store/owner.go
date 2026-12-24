package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
)

const (
	// ofVehicle selects the rows of one vehicle and one owner. It needs rowsOf. Two missing owners are equal, so a VIN
	// history finds only rows without an owner, and an account only its own.
	ofVehicle = " WHERE vehicle=? AND owner IS NOT DISTINCT FROM ?"
	// ofReport joins entries x of a user with their report. It needs rowsOf too.
	ofReport = " x JOIN reports r ON r.id=x.report AND r.owner IS NOT DISTINCT FROM x.owner" +
		" WHERE r.vehicle=? AND r.owner IS NOT DISTINCT FROM ?"
)

// rowsOf returns the arguments of ofVehicle and ofReport, then more.
func rowsOf(v Vehicle, more ...any) []any { return append([]any{v.Key, nullable(v.Owner)}, more...) }

// lock returns the key for exclusive. All writes of an account and the end of its sessions share one lock.
func (v Vehicle) lock() string { return cmp.Or(v.Owner, v.Key) }

// refuseOther returns sql.ErrNoRows if v.Key is a vehicle of another owner. The foreign key accepts a new row without
// an owner for every vehicle.
func refuseOther(ctx context.Context, tx *sql.Tx, v Vehicle) error {
	const query = "SELECT EXISTS(SELECT 1 FROM vehicles WHERE id=? AND owner IS DISTINCT FROM ?)"
	var other bool
	if err := tx.QueryRowContext(ctx, query, rowsOf(v)...).Scan(&other); err != nil {
		return err
	}
	if other {
		return sql.ErrNoRows
	}
	return nil
}

// found returns sql.ErrNoRows if a statement changed nothing.
func found(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(sql.ErrNoRows, err)
	}
	return nil
}
