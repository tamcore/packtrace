package store

import (
	"context"
	"time"
)

// Bounds identifies an interval reproducibly: the same algorithm on the same bytes yields the same bounds.
type Bounds struct {
	Algorithm string
	From, To  float64
}

// Confirm records in a live session that the owner accepted an ambiguous interval. The original result stays untouched.
func (s *Store) Confirm(ctx context.Context, token string, v Vehicle, now time.Time, id string, b Bounds) error {
	const query = `INSERT INTO confirmations(report,algorithm,from_s,to_s,owner,created)
SELECT id,?,?,?,owner,? FROM reports` + ofVehicle + ` AND id=?
ON CONFLICT (report,algorithm,from_s,to_s) DO UPDATE SET created=excluded.created
WHERE confirmations.owner IS NOT DISTINCT FROM excluded.owner`
	return s.writeReport(ctx, token, v, now, id, query,
		append([]any{b.Algorithm, b.From, b.To, now.UnixNano()}, rowsOf(v, id)...)...)
}

func (s *Store) Confirmed(ctx context.Context, v Vehicle, id string) ([]Bounds, error) {
	const query = "SELECT x.algorithm,x.from_s,x.to_s FROM confirmations" + ofReport + " AND r.id=?"
	if checkUUID(id) != nil {
		return nil, nil // as for an unknown report
	}
	rows, err := s.db.QueryContext(ctx, query, rowsOf(v, id)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Bounds
	for rows.Next() {
		var b Bounds
		if err = rows.Scan(&b.Algorithm, &b.From, &b.To); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
