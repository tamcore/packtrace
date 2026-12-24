package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"
)

// PageSize is the number of rows on a page of a list over several vehicles.
const PageSize = 100

// Item is a report or a battery test in a list over several vehicles. The other one is nil. Without a row in vehicles,
// Vehicle has only its Key.
type Item struct {
	Vehicle Vehicle
	Report  *Entry
	Test    *TestEntry
}

// selection limits a list. where is a constant text about the rows x of reports and of independent_tests, with numbered
// placeholders for args.
type selection struct {
	where string
	args  []any
	// byVehicle keeps the rows of a vehicle together.
	byVehicle bool
}

// ofAccount uses IS TRUE to keep SQLite from the index of the owner. The index vehicle_history has all columns that a
// page needs from the reports.
func ofAccount(account, vehicle string) selection {
	if vehicle != "" {
		return selection{where: "x.vehicle=?2 AND (x.owner=?1) IS TRUE", args: []any{nullable(account), vehicle}}
	}
	return selection{where: "x.vehicle IN (SELECT id FROM vehicles WHERE owner=?1) AND (x.owner=?1) IS TRUE",
		args: []any{nullable(account)}}
}

// Mine returns a page of the reports and battery tests of the account, the newest entry first, and the number of all. A
// vehicle limits them to one of the account.
func (s *Store) Mine(ctx context.Context, account, vehicle string, page int) ([]Item, int, error) {
	if vehicle != "" {
		if err := checkRandomID(vehicle); err != nil {
			return nil, 0, err
		}
	}
	return s.page(ctx, ofAccount(account, vehicle), page)
}

// rows finds the rows of a page. The last two arguments are the limit and the offset.
func (sel selection) rows() string {
	order := "created DESC,id"
	if sel.byVehicle {
		order = "vehicle," + order
	}
	return fmt.Sprintf(`SELECT CAST(x.id AS TEXT) AS id,x.vehicle,x.created,x.name,
CASE WHEN x.inputs_expired IS NULL THEN 0 ELSE 1 END AS expired,1 AS report FROM reports x WHERE %[1]s
UNION ALL SELECT x.id,x.vehicle,x.created,NULL,0,0 FROM independent_tests x WHERE %[1]s
ORDER BY %[4]s LIMIT ?%[2]d OFFSET ?%[3]d`, sel.where, len(sel.args)+1, len(sel.args)+2, order)
}

// among limits the selection to some IDs in the column x.id.
func (sel selection) among(ids []any) selection {
	marks := make([]string, len(ids))
	for i := range ids {
		marks[i] = fmt.Sprintf("?%d", len(sel.args)+i+1)
	}
	return selection{where: sel.where + " AND x.id IN (" + strings.Join(marks, ",") + ")",
		args: slices.Concat(sel.args, ids)}
}

// listedRow is a row of a page whose content is not loaded yet.
type listedRow struct {
	item Item
	saved
	isReport bool
}

// page returns one page and the number of all rows. A row that another request deletes in the meantime is left out.
func (s *Store) page(ctx context.Context, sel selection, number int) ([]Item, int, error) {
	total := 0
	count := "SELECT (SELECT count(*) FROM reports x WHERE " + sel.where +
		")+(SELECT count(*) FROM independent_tests x WHERE " + sel.where + ")"
	if err := s.db.QueryRowContext(ctx, count, sel.args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.rowsOn(ctx, sel, number)
	if err != nil {
		return nil, 0, err
	}
	for _, load := range []func(context.Context, selection, []*listedRow) error{s.addVehicles, s.addReports,
		s.addEntries} {
		if err = load(ctx, sel, rows); err != nil {
			return nil, 0, err
		}
	}
	out := make([]Item, 0, len(rows))
	for _, r := range rows {
		if r.item.Report != nil || r.item.Test != nil {
			out = append(out, r.item)
		}
	}
	return out, total, nil
}

func (s *Store) rowsOn(ctx context.Context, sel selection, number int) ([]*listedRow, error) {
	var out []*listedRow
	args := slices.Concat(sel.args, []any{PageSize, (max(number, 1) - 1) * PageSize})
	err := s.query(ctx, sel.rows(), func(row scanner) error {
		var r listedRow
		var created int64
		var name sql.NullString
		err := row.Scan(&r.ID, &r.item.Vehicle.Key, &created, &name, &r.Expired, &r.isReport)
		r.Name, r.Created = name.String, time.Unix(0, created).UTC()
		out = append(out, &r)
		return err
	}, args...)
	return out, err
}

func (s *Store) addVehicles(ctx context.Context, _ selection, rows []*listedRow) error {
	var ids []any
	of := map[string][]*listedRow{}
	for _, r := range rows {
		id := r.item.Vehicle.Key
		if of[id] == nil {
			ids = append(ids, id)
		}
		of[id] = append(of[id], r)
	}
	if len(ids) == 0 {
		return nil
	}
	all := selection{where: "TRUE"}.among(ids)
	query := selectVehicle + " WHERE " + strings.ReplaceAll(all.where, "x.id", "v.id")
	return s.query(ctx, query, func(row scanner) error {
		v, err := scanVehicle(row)
		for _, r := range of[v.Key] {
			r.item.Vehicle = v
		}
		return err
	}, all.args...)
}

// addReports checks the selection again, because a report can get another owner in the meantime.
func (s *Store) addReports(ctx context.Context, sel selection, rows []*listedRow) error {
	ids, byID := pick(rows, true)
	if len(ids) == 0 {
		return nil
	}
	sel = sel.among(ids)
	var found []*listedRow
	const fields = "SELECT CAST(x.id AS TEXT),s.data,s.engine,s.profile,(SELECT captured FROM captures c " +
		"WHERE c.report=x.id AND c.owner IS NOT DISTINCT FROM x.owner) FROM reports x LEFT JOIN summaries s ON s.report=x.id"
	err := s.query(ctx, fields+" WHERE "+sel.where, func(row scanner) error {
		var id, engine string
		var data, profile []byte
		var corrected sql.NullString
		if err := row.Scan(&id, &data, &engine, &profile, &corrected); err != nil {
			return err
		}
		r := byID[id]
		r.result, r.profile, r.Engine, r.Corrected = data, profile, engine, corrected.String
		found = append(found, r)
		return nil
	}, sel.args...)
	if err != nil {
		return err
	}
	for _, r := range found {
		r.Alias = "VIN ending " + r.item.Vehicle.Suffix
		e, err := r.decode()
		if err != nil {
			return err
		}
		r.item.Report = &e
	}
	return nil
}

func (s *Store) addEntries(ctx context.Context, sel selection, rows []*listedRow) error {
	ids, byID := pick(rows, false)
	if len(ids) == 0 {
		return nil
	}
	sel = sel.among(ids)
	const fields = "SELECT x.id,x.revision,x.data FROM independent_tests x WHERE "
	return s.query(ctx, fields+sel.where, func(row scanner) error {
		e, err := testEntry(row)
		if err == nil {
			byID[e.ID].item.Test = &e
		}
		return err
	}, sel.args...)
}

func pick(rows []*listedRow, reports bool) ([]any, map[string]*listedRow) {
	var ids []any
	byID := map[string]*listedRow{}
	for _, r := range rows {
		if r.isReport == reports {
			ids = append(ids, r.ID)
			byID[r.ID] = r
		}
	}
	return ids, byID
}
