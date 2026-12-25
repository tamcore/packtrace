package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var (
	// ErrWrongVIN refuses an assignment from a VIN history, because the typed VIN has another digest.
	ErrWrongVIN = errors.New("the VIN does not belong to these entries")
	// ErrMoved reports that a selected entry is not in its old place, or that the account is gone.
	ErrMoved = errors.New("an entry or the account changed")
)

// Selection has reports and battery tests of one vehicle, or of one VIN history.
type Selection struct {
	From           Vehicle
	Reports, Tests []string
}

// each runs f for every entry. It returns ErrMoved for an empty selection or an ID that nothing can have.
func (s Selection) each(f func(table, id string) error) error {
	if len(s.Reports)+len(s.Tests) == 0 {
		return ErrMoved
	}
	for _, id := range s.Reports {
		if checkUUID(id) != nil {
			return ErrMoved
		}
		if err := f(reportTable, id); err != nil {
			return moved(err)
		}
	}
	for _, id := range s.Tests {
		if checkRandomID(id) != nil {
			return ErrMoved
		}
		if err := f(testTable, id); err != nil {
			return moved(err)
		}
	}
	return nil
}

func moved(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrMoved
	}
	return err
}

// Assign moves the selected entries to the vehicle of the account with the same VIN, and creates it if necessary. It
// moves all of them or none. Only a VIN history needs car, which comes from VehicleFor. The vehicle and all other
// entries keep their owner. Token must be a session of an admin.
func (s *Store) Assign(ctx context.Context, token string, sel Selection, account string, car Vehicle,
	now time.Time) (Vehicle, error) {
	if checkUUID(account) != nil || account == sel.From.Owner {
		return Vehicle{}, ErrMoved
	}
	var to Vehicle
	err := s.asAdmin(ctx, token, now, func(tx *sql.Tx, now time.Time) error {
		car, err := sameCar(ctx, tx, sel.From, car)
		if err != nil {
			return err
		}
		if to, err = findOrAdd(ctx, tx, account, car, now); err != nil {
			return moved(err)
		}
		err = sel.each(func(table, id string) error { return move(ctx, tx, sel.From, to, table, id) })
		if err != nil {
			return err
		}
		if len(sel.Reports) > 0 { // a vehicle can have a profile before its first report
			if err = forgetEmpty(ctx, tx, sel.From); err != nil {
				return err
			}
		}
		return endSessions(ctx, tx, sel.From)
	})
	if err != nil {
		return Vehicle{}, err
	}
	return to, nil
}

// sameCar returns the digest and the ending of the VIN of from. A VIN history has no ending, so somebody must type it.
func sameCar(ctx context.Context, tx *sql.Tx, from, typed Vehicle) (Vehicle, error) {
	var car Vehicle
	err := tx.QueryRowContext(ctx, "SELECT vin_digest,suffix FROM vehicles WHERE id=? AND owner IS NOT DISTINCT FROM ?",
		rowsOf(from)...).Scan(&car.Key, &car.Suffix)
	switch {
	case !errors.Is(err, sql.ErrNoRows):
		return car, err
	case from.Owner != "":
		return car, ErrMoved
	case typed.Key != from.Key || typed.Owner != "":
		return car, ErrWrongVIN
	}
	return typed, nil
}

// move changes one entry, because SQLite keeps all changed pages of one statement in memory.
func move(ctx context.Context, tx *sql.Tx, from, to Vehicle, table, id string) error {
	err := found(tx.ExecContext(ctx, "UPDATE "+table+` SET owner=?1,vehicle=?2
WHERE id=?3 AND vehicle=?4 AND owner IS NOT DISTINCT FROM ?5`, to.Owner, to.Key, id, from.Key, nullable(from.Owner)))
	if err != nil || table != reportTable {
		return err
	}
	for _, table := range entryTables {
		if _, err = tx.ExecContext(ctx, "UPDATE "+table+" SET owner=? WHERE report=?", to.Owner, id); err != nil {
			return err
		}
	}
	return nil
}

// endSessions ends the access of the earlier owner.
func endSessions(ctx context.Context, tx *sql.Tx, from Vehicle) error {
	query, key := "DELETE FROM sessions WHERE vehicle=?", from.Key
	if from.Owner != "" {
		query, key = "DELETE FROM account_sessions WHERE account=?", from.Owner
	}
	_, err := tx.ExecContext(ctx, query, key)
	return err
}

// DeleteUnowned deletes the selected entries of a VIN history or of a deleted account, all of them or none. An entry of
// an account belongs to its owner and gives ErrMoved. Token must be a session of an admin.
func (s *Store) DeleteUnowned(ctx context.Context, token string, sel Selection, now time.Time) error {
	if sel.From.Owner != "" {
		return ErrMoved
	}
	err := s.asAdmin(ctx, token, now, func(tx *sql.Tx, _ time.Time) error {
		return sel.each(func(table, id string) error {
			if table == testTable {
				return found(tx.ExecContext(ctx, "DELETE FROM "+table+ofVehicle+" AND id=?", rowsOf(sel.From, id)...))
			}
			var there bool
			err := tx.QueryRowContext(ctx, "SELECT true FROM "+table+ofVehicle+" AND id=?", rowsOf(sel.From, id)...).
				Scan(&there)
			if err != nil {
				return err
			}
			return removeReport(ctx, tx, sel.From, id)
		})
	})
	if err != nil {
		return err
	}
	return s.checkpoint(ctx)
}

// SameRecordings returns the selected reports with original files that the account already has for this car.
func (s *Store) SameRecordings(ctx context.Context, sel Selection, account string, car Vehicle) ([]string, error) {
	const query = `SELECT EXISTS(SELECT 1 FROM reports x JOIN reports y ON y.owner=?2 AND y.inputs_expired IS NULL
AND length(y.first_export)=length(x.first_export) AND y.first_export=x.first_export
AND y.second_export IS NOT DISTINCT FROM x.second_export
JOIN vehicles v ON v.id=y.vehicle AND v.vin_digest=coalesce((SELECT vin_digest FROM vehicles WHERE id=?3),?4)
WHERE x.id=?1 AND x.vehicle=?3 AND x.owner IS NOT DISTINCT FROM ?5 AND x.inputs_expired IS NULL)`
	if checkUUID(account) != nil {
		return nil, ErrMoved
	}
	var out []string
	err := sel.each(func(table, id string) error {
		if table != reportTable {
			return nil
		}
		var same bool
		err := s.db.QueryRowContext(ctx, query, id, account, sel.From.Key, car.Key, nullable(sel.From.Owner)).Scan(&same)
		if same {
			out = append(out, id)
		}
		return err
	})
	return out, err
}
