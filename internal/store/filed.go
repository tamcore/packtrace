package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// Filed is a report or a battery test with its place, for an admin. Login is empty without an owner.
type Filed struct {
	ID, Login string
	Created   time.Time
	Vehicle   Vehicle
	// Name is the optional name of a report. Test has the values of a battery test.
	Name string
	Test battery.IndependentTest
}

// Place names the owner and the vehicle.
func (f Filed) Place() string { return f.Vehicle.Place(f.Login) }

// Place names the vehicle and its owner, who has this login. A VIN history has no number and stores no VIN, so it shows
// the start of its key. A public report shows the start of the digest of its link.
func (v Vehicle) Place(login string) string {
	switch {
	case v.Public():
		return "Public link " + v.Key[len(linkKey):][:8]
	case v.Number == 0:
		return "VIN history " + v.Key[:min(8, len(v.Key))]
	case v.Owner == "":
		return "Deleted account · " + v.Label()
	}
	return login + " · " + v.Label()
}

// testTable has the battery tests that a user entered.
const testTable = "independent_tests"

func filed(row scanner, table string) (Filed, error) {
	var f Filed
	var created int64
	var number sql.NullInt64
	var content, owner, login, suffix, name sql.NullString
	err := row.Scan(&f.ID, &created, &content, &f.Vehicle.Key, &owner, &login, &suffix, &number, &name)
	if err != nil {
		return f, err
	}
	f.Created, f.Login = time.Unix(0, created).UTC(), login.String
	f.Vehicle.Owner, f.Vehicle.Suffix, f.Vehicle.Name = owner.String, suffix.String, name.String
	f.Vehicle.Number = int(number.Int64)
	if table != testTable {
		f.Name = content.String
		return f, nil
	}
	f.Test, err = decodeTest([]byte(content.String))
	return f, err
}

// AllEntries returns a page of the reports and battery tests of all owners, the newest first, and the number of all.
// With unowned, it returns those without an owner, together by vehicle.
func (s *Store) AllEntries(ctx context.Context, unowned bool, page int) ([]Item, int, error) {
	return s.page(ctx, ofAll(unowned), page)
}

// ofAll uses IS TRUE for the same reason as ofAccount.
func ofAll(unowned bool) selection {
	if unowned {
		return selection{where: "(x.owner IS NULL) IS TRUE", byVehicle: true}
	}
	return selection{where: "TRUE"}
}

// Logins returns the login of each account by its ID.
func (s *Store) Logins(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	err := s.query(ctx, "SELECT id,login FROM accounts", func(row scanner) error {
		var id, login string
		err := row.Scan(&id, &login)
		out[id] = login
		return err
	})
	return out, err
}

// filedQuery reads no result and no original file. For the reports of one vehicle, SQLite needs only the index
// vehicle_history.
func filedQuery(table, which string) string {
	content := "name"
	if table == testTable {
		content = "data"
	}
	return "SELECT id,created," + content + ",vehicle,owner," +
		"(SELECT login FROM accounts WHERE id=x.owner)," +
		"(SELECT suffix FROM vehicles WHERE id=x.vehicle)," +
		"(SELECT number FROM vehicles WHERE id=x.vehicle)," +
		"(SELECT name FROM vehicles WHERE id=x.vehicle) FROM " + table + " x" + which
}

func (s *Store) filed(ctx context.Context, table, which string, args ...any) ([]Filed, error) {
	entries, err := s.db.QueryContext(ctx, filedQuery(table, which), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = entries.Close() }()
	var out []Filed
	for entries.Next() {
		f, err := filed(entries, table)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, entries.Err()
}

const (
	newestThere = ofVehicle + " ORDER BY created DESC,id LIMIT ?"
	itselfFirst = ofVehicle + " ORDER BY id=? DESC,created DESC,id LIMIT ?"
)

// neighbours returns the newest entries of one table at the place of f, first f itself, and the number of all.
func (s *Store) neighbours(ctx context.Context, table string, f Filed, limit int) ([]Filed, int, error) {
	var total int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM "+table+ofVehicle, rowsOf(f.Vehicle)...).Scan(&total)
	if err != nil {
		return nil, 0, err
	}
	which, args := newestThere, rowsOf(f.Vehicle, limit)
	if (table == testTable) == (f.Test.Provider != "") {
		which, args = itselfFirst, rowsOf(f.Vehicle, f.ID, limit)
	}
	list, err := s.filed(ctx, table, which, args...)
	return list, total, err
}

// Neighbours returns the reports and the battery tests at the place of f, each at most limit: first f itself, then the
// newest. It also returns the number of all entries there.
func (s *Store) Neighbours(ctx context.Context, f Filed, limit int) (reports, tests []Filed, total int, err error) {
	reports, total, err = s.neighbours(ctx, reportTable, f, limit)
	if err != nil {
		return nil, nil, 0, err
	}
	tests, more, err := s.neighbours(ctx, testTable, f, limit)
	return reports, tests, total + more, err
}

// ReportOf returns a report of any owner with its place, or sql.ErrNoRows.
func (s *Store) ReportOf(ctx context.Context, id string) (Filed, error) {
	if err := checkUUID(id); err != nil {
		return Filed{}, err
	}
	return s.one(ctx, reportTable, id)
}

// TestOf returns a battery test of any owner with its place, or sql.ErrNoRows.
func (s *Store) TestOf(ctx context.Context, id string) (Filed, error) {
	if err := checkRandomID(id); err != nil {
		return Filed{}, err
	}
	return s.one(ctx, testTable, id)
}

func (s *Store) one(ctx context.Context, table, id string) (Filed, error) {
	list, err := s.filed(ctx, table, " WHERE id=?", id)
	if err == nil && len(list) == 0 {
		err = sql.ErrNoRows
	}
	if err != nil {
		return Filed{}, err
	}
	return list[0], nil
}

// Ownership counts the accounts and the entries without an owner: public reports, and those of VIN histories
// and of deleted accounts.
type Ownership struct {
	Accounts                   int
	PublicReports              int
	VINReports, VINTests       int
	FormerReports, FormerTests int
}

func (s *Store) Ownership(ctx context.Context) (Ownership, error) {
	const (
		count   = "(SELECT count(*) FROM "
		unowned = " x WHERE owner IS NULL"
		former  = unowned + " AND EXISTS(SELECT 1 FROM vehicles v WHERE v.id=x.vehicle))"
		public  = unowned + " AND vehicle LIKE '" + linkKey + "%')"
	)
	var o Ownership
	err := s.db.QueryRowContext(ctx, "SELECT "+count+"accounts),"+
		count+reportTable+unowned+"),"+count+testTable+unowned+"),"+
		count+reportTable+former+","+count+testTable+former+","+
		count+reportTable+public).
		Scan(&o.Accounts, &o.VINReports, &o.VINTests, &o.FormerReports, &o.FormerTests, &o.PublicReports)
	o.VINReports -= o.FormerReports + o.PublicReports
	o.VINTests -= o.FormerTests
	return o, err
}
