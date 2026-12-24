package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// SetDashboard stores manual readings for one report selection in a live session. Snapshot pairs use zero Bounds.
func (s *Store) SetDashboard(ctx context.Context, token string, v Vehicle, now time.Time, id string, b Bounds,
	d battery.Dashboard) error {
	const query = `INSERT INTO dashboards(report,algorithm,from_s,to_s,owner,start_pct,end_pct,created)
SELECT id,?,?,?,owner,?,?,? FROM reports` + ofVehicle + ` AND id=?
ON CONFLICT (report,algorithm,from_s,to_s) DO UPDATE
SET start_pct=excluded.start_pct,end_pct=excluded.end_pct,created=excluded.created
WHERE dashboards.owner IS NOT DISTINCT FROM excluded.owner`
	return s.writeReport(ctx, token, v, now, id, query,
		append([]any{b.Algorithm, b.From, b.To, d.Start, d.End, now.UnixNano()}, rowsOf(v, id)...)...)
}

// Dashboard returns the readings of one selection, or nil when none were entered.
func (s *Store) Dashboard(ctx context.Context, v Vehicle, id string, b Bounds) (*battery.Dashboard, error) {
	const query = "SELECT x.start_pct,x.end_pct FROM dashboards" + ofReport +
		" AND r.id=? AND x.algorithm=? AND x.from_s=? AND x.to_s=?"
	if checkUUID(id) != nil {
		return nil, nil // as for an unknown report
	}
	var d battery.Dashboard
	err := s.db.QueryRowContext(ctx, query, rowsOf(v, id, b.Algorithm, b.From, b.To)...).Scan(&d.Start, &d.End)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}
