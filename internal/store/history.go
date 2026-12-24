package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// CorrectCapture stores the capture date of a report beside the original, or clears it with an empty day.
// It writes only while token is a live session of v.
func (s *Store) CorrectCapture(ctx context.Context, token string, v Vehicle, now time.Time, id, day string) error {
	if day != "" {
		const query = "INSERT INTO captures(report,owner,captured,created) SELECT id,owner,?,? FROM reports" + ofVehicle +
			` AND id=? ON CONFLICT (report) DO UPDATE SET captured=excluded.captured,created=excluded.created
WHERE captures.owner IS NOT DISTINCT FROM excluded.owner`
		return s.writeReport(ctx, token, v, now, id, query, append([]any{day, now.UnixNano()}, rowsOf(v, id)...)...)
	}
	return s.inSession(ctx, token, v, now, func(tx *sql.Tx) error {
		if err := checkUUID(id); err != nil {
			return err
		}
		var report string
		err := tx.QueryRowContext(ctx, "SELECT id FROM reports"+ofVehicle+" AND id=?", rowsOf(v, id)...).Scan(&report)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM captures WHERE report=? AND owner IS NOT DISTINCT FROM ?", report,
			nullable(v.Owner))
		return err
	})
}

// Past is a report with what the user added to its figures.
type Past struct {
	Entry
	Confirmed []Bounds
	Readings  map[Bounds]battery.Dashboard
	// File is equal for reports with the same source files. It is empty if there is no other one.
	File         string
	first, other int // sizes of the source files, -1 without a second one
}

// Past returns the newest imports of v, at most limit, and the number of all its reports. Their intervals are
// outlines, see battery.Report.Reduced.
func (s *Store) Past(ctx context.Context, v Vehicle, limit int) ([]Past, int, error) {
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM reports"+ofVehicle, rowsOf(v)...).
		Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.recent(ctx, v, limit)
	if err != nil {
		return nil, 0, err
	}
	out, index := make([]Past, len(rows)), map[string]int{}
	for i, row := range rows {
		if out[i].Entry, err = row.decode(); err != nil {
			return nil, 0, err
		}
		if err = json.Unmarshal(row.intervals, &out[i].Intervals); err != nil {
			return nil, 0, err
		}
		index[row.ID] = i
	}
	return out, total, errors.Join(s.addConfirmed(ctx, v, out, index), s.addReadings(ctx, v, out, index),
		s.addSizes(ctx, v, out, index), s.markCopies(ctx, v, out))
}

// outline is a saved row with the intervals of its summary.
type outline struct {
	saved
	intervals []byte
}

func (s *Store) recent(ctx context.Context, v Vehicle, limit int) ([]outline, error) {
	var out []outline
	err := s.each(ctx, "SELECT "+summaryFields+",s.intervals"+listed+" LIMIT ?", v, func(row scanner) error {
		var o outline
		var err error
		o.saved, err = scan(row, v, &o.intervals)
		out = append(out, o)
		return err
	}, limit)
	return out, err
}

func (s *Store) addConfirmed(ctx context.Context, v Vehicle, ps []Past, index map[string]int) error {
	const query = "SELECT x.report,x.algorithm,x.from_s,x.to_s FROM confirmations" + ofReport
	return s.each(ctx, query, v, func(row scanner) error {
		var id string
		var b Bounds
		err := row.Scan(&id, &b.Algorithm, &b.From, &b.To)
		if i, ok := index[id]; ok {
			ps[i].Confirmed = append(ps[i].Confirmed, b)
		}
		return err
	})
}

func (s *Store) addReadings(ctx context.Context, v Vehicle, ps []Past, index map[string]int) error {
	const query = "SELECT x.report,x.algorithm,x.from_s,x.to_s,x.start_pct,x.end_pct FROM dashboards" + ofReport
	return s.each(ctx, query, v, func(row scanner) error {
		var id string
		var b Bounds
		var d battery.Dashboard
		err := row.Scan(&id, &b.Algorithm, &b.From, &b.To, &d.Start, &d.End)
		if i, ok := index[id]; ok {
			if ps[i].Readings == nil {
				ps[i].Readings = map[Bounds]battery.Dashboard{}
			}
			ps[i].Readings[b] = d
		}
		return err
	})
}

// sizesOf selects the lengths of the sources of n reports.
func sizesOf(n int) string {
	return "SELECT id,length(first_export),coalesce(length(second_export),-1) FROM reports" + ofVehicle +
		" AND id IN (?" + strings.Repeat(",?", n-1) + ")"
}

func (s *Store) addSizes(ctx context.Context, v Vehicle, ps []Past, index map[string]int) error {
	if len(ps) == 0 {
		return nil
	}
	ids := make([]any, len(ps))
	for i, p := range ps {
		ids[i] = p.ID
	}
	return s.each(ctx, sizesOf(len(ps)), v, func(row scanner) error {
		var id string
		var first, other int
		err := row.Scan(&id, &first, &other)
		if i, ok := index[id]; ok {
			ps[i].first, ps[i].other = first, other
		}
		return err
	}, ids...)
}

func (s *Store) each(ctx context.Context, query string, v Vehicle, use func(scanner) error, more ...any) error {
	return s.query(ctx, query, use, rowsOf(v, more...)...)
}

func (s *Store) query(ctx context.Context, query string, use func(scanner) error, args ...any) error {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err = use(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// maxCompared limits the files that a page view reads. A larger one is a recording, which its counters identify.
const maxCompared = 256 << 10

// markCopies compares the source files of v. It reads each file at most once, and only if another one has its size.
func (s *Store) markCopies(ctx context.Context, v Vehicle, ps []Past) error {
	type sizes struct{ first, other int }
	type source struct {
		sizes
		sum [sha256.Size]byte
	}
	count := map[sizes]int{}
	for _, p := range ps {
		count[sizes{p.first, p.other}]++
	}
	seen := map[source]int{}
	for i, p := range ps {
		k := sizes{p.first, p.other}
		if p.first == 0 || p.first+max(p.other, 0) > maxCompared || count[k] < 2 {
			continue
		}
		var a, b []byte
		err := s.db.QueryRowContext(ctx, "SELECT first_export,second_export FROM reports"+ofVehicle+" AND id=?",
			rowsOf(v, p.ID)...).Scan(&a, &b)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		src := source{k, sha256.Sum256(slices.Concat(a, b))}
		if j, ok := seen[src]; ok {
			ps[i].File, ps[j].File = ps[j].ID, ps[j].ID
		} else {
			seen[src] = i
		}
	}
	return nil
}
