package store

import (
	"context"
	"database/sql"
	"time"
)

// Bounds identifies an interval reproducibly: the same algorithm on the same bytes yields the same bounds.
type Bounds struct {
	Algorithm string
	From, To  float64
}

// Confirm records that the owner accepted an ambiguous interval. The original result stays untouched.
func (s *Store) Confirm(ctx context.Context, v Vehicle, id string, b Bounds, now time.Time) error {
	const query = `INSERT INTO confirmations(report,algorithm,from_s,to_s,created)
SELECT id,?,?,?,? FROM reports WHERE id=? AND vehicle=?
ON CONFLICT DO UPDATE SET created=excluded.created`
	res, err := s.db.ExecContext(ctx, query, b.Algorithm, b.From, b.To, now.UnixNano(), id, v.Key)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) Confirmed(ctx context.Context, v Vehicle, id string) ([]Bounds, error) {
	const query = `SELECT c.algorithm,c.from_s,c.to_s FROM confirmations c JOIN reports r ON r.id=c.report
WHERE r.id=? AND r.vehicle=?`
	rows, err := s.db.QueryContext(ctx, query, id, v.Key)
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
