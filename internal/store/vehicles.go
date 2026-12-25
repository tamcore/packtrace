package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Label names a vehicle of an account on every page. The number tells two vehicles with one name or ending apart.
func (v Vehicle) Label() string {
	label := fmt.Sprintf("Vehicle %d · VIN ending %s", v.Number, v.Suffix)
	if v.Name != "" {
		label = v.Name + " · " + label
	}
	return label
}

const selectVehicle = "SELECT v.id,v.suffix,v.owner,v.number,v.name FROM vehicles v"

func scanVehicle(row scanner) (Vehicle, error) {
	var v Vehicle
	var owner, name sql.NullString // a deleted account leaves its vehicles without an owner
	if err := row.Scan(&v.Key, &v.Suffix, &owner, &v.Number, &name); err != nil {
		return Vehicle{}, err
	}
	v.Owner, v.Name = owner.String, name.String
	return v, nil
}

// AddVehicle returns the vehicle of the account for the VIN of car, which comes from VehicleFor. It creates the vehicle
// if the account has none for this VIN. It never tells whether another account has one.
func (s *Store) AddVehicle(ctx context.Context, token, account string, car Vehicle, now time.Time) (Vehicle, error) {
	var v Vehicle
	err := s.inAccount(ctx, account, token, Account{ID: account}, now, func(tx *sql.Tx, now time.Time) (err error) {
		v, err = findOrAdd(ctx, tx, account, car, now)
		return err
	})
	if err != nil {
		return Vehicle{}, err
	}
	return v, nil
}

// findOrAdd finds or creates the vehicle. The caller holds the lock of the account, so no number is given twice.
func findOrAdd(ctx context.Context, tx *sql.Tx, account string, car Vehicle, now time.Time) (Vehicle, error) {
	if car.Key == "" || car.Owner != "" {
		return Vehicle{}, errors.New("a new vehicle needs a VIN")
	}
	v, err := scanVehicle(tx.QueryRowContext(ctx, selectVehicle+" WHERE v.owner=? AND v.vin_digest=?", account, car.Key))
	if !errors.Is(err, sql.ErrNoRows) {
		return v, err
	}
	v = Vehicle{Key: randomID(), Suffix: car.Suffix, Owner: account}
	const next = "UPDATE accounts SET last_vehicle=last_vehicle+1 WHERE id=? RETURNING last_vehicle"
	if err = tx.QueryRowContext(ctx, next, account).Scan(&v.Number); err != nil {
		return Vehicle{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO vehicles(id,owner,vin_digest,suffix,number,created)
VALUES(?,?,?,?,?,?)`, v.Key, account, car.Key, v.Suffix, v.Number, now.UnixNano())
	return v, err
}

// Vehicles returns the vehicles of the account in the order of their numbers.
func (s *Store) Vehicles(ctx context.Context, account string) ([]Vehicle, error) {
	rows, err := s.db.QueryContext(ctx, selectVehicle+" WHERE v.owner=? ORDER BY v.number", nullable(account))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Vehicle
	for rows.Next() {
		v, err := scanVehicle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// VehicleByID returns a vehicle of the account. For every other ID it returns sql.ErrNoRows, like VehicleOfReport and
// VehicleOfTest.
func (s *Store) VehicleByID(ctx context.Context, account, id string) (Vehicle, error) {
	if err := checkRandomID(id); err != nil {
		return Vehicle{}, err
	}
	return s.vehicle(ctx, " WHERE v.owner=? AND v.id=?", account, id)
}

// VehicleByVIN returns the vehicle of the account for the VIN of car, which comes from VehicleFor, or sql.ErrNoRows.
func (s *Store) VehicleByVIN(ctx context.Context, account string, car Vehicle) (Vehicle, error) {
	return s.vehicle(ctx, " WHERE v.owner=? AND v.vin_digest=?", account, car.Key)
}

// VehicleOfReport returns the vehicle of the account that a report belongs to.
func (s *Store) VehicleOfReport(ctx context.Context, account, report string) (Vehicle, error) {
	if err := checkUUID(report); err != nil {
		return Vehicle{}, err
	}
	return s.vehicle(ctx, " JOIN reports x ON x.vehicle=v.id AND x.owner=v.owner WHERE v.owner=? AND x.id=?", account,
		report)
}

// VehicleOfTest returns the vehicle of the account that an independent test belongs to.
func (s *Store) VehicleOfTest(ctx context.Context, account, test string) (Vehicle, error) {
	if err := checkRandomID(test); err != nil {
		return Vehicle{}, err
	}
	return s.vehicle(ctx, " JOIN independent_tests x ON x.vehicle=v.id AND x.owner=v.owner WHERE v.owner=? AND x.id=?",
		account, test)
}

// vehicle finds nothing without an account, because a missing owner equals nothing here.
func (s *Store) vehicle(ctx context.Context, where, account, id string) (Vehicle, error) {
	return scanVehicle(s.db.QueryRowContext(ctx, selectVehicle+where, nullable(account), id))
}

// NameVehicle sets the name of a vehicle or, with an empty name, clears it.
func (s *Store) NameVehicle(ctx context.Context, token string, v Vehicle, now time.Time, name string) error {
	return s.inSession(ctx, token, v, now, func(tx *sql.Tx) error {
		return found(tx.ExecContext(ctx, "UPDATE vehicles SET name=? WHERE id=? AND owner=?", nullable(name), v.Key,
			nullable(v.Owner)))
	})
}
