package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// SetDashboard stores manual readings for one report selection. Snapshot pairs use zero Bounds.
func (s *Store) SetDashboard(ctx context.Context, v Vehicle, id string, b Bounds, d battery.Dashboard,
	now time.Time) error {
	const query = `INSERT INTO dashboards(report,algorithm,from_s,to_s,start_pct,end_pct,created)
SELECT id,?,?,?,?,?,? FROM reports WHERE id=? AND vehicle=?
ON CONFLICT DO UPDATE SET start_pct=excluded.start_pct,end_pct=excluded.end_pct,created=excluded.created`
	res, err := s.db.ExecContext(ctx, query, b.Algorithm, b.From, b.To, d.Start, d.End, now.UnixNano(), id, v.Key)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// Dashboard returns the readings of one selection, or nil when none were entered.
func (s *Store) Dashboard(ctx context.Context, v Vehicle, id string, b Bounds) (*battery.Dashboard, error) {
	const query = `SELECT d.start_pct,d.end_pct FROM dashboards d JOIN reports r ON r.id=d.report
WHERE r.id=? AND r.vehicle=? AND d.algorithm=? AND d.from_s=? AND d.to_s=?`
	var d battery.Dashboard
	err := s.db.QueryRowContext(ctx, query, id, v.Key, b.Algorithm, b.From, b.To).Scan(&d.Start, &d.End)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}
