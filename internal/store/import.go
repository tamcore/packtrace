package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// Import saves an upload only while token is a live session of v, checked in the same transaction. A password change
// ends all sessions, so an upload authorized before it is refused with ErrDenied. An equal import of a native
// recording returns the report that already exists.
func (s *Store) Import(ctx context.Context, token string, v Vehicle, now time.Time, r battery.Report,
	p battery.Profile, raw []string, name string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	var live bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sessions WHERE digest=? AND vehicle=? AND expires>?)",
		digest(token), v.Key, now.Unix()).Scan(&live); err != nil {
		return "", err
	}
	if !live {
		return "", ErrDenied
	}
	if r.Native != nil {
		if id, err := imported(ctx, tx, v, p, raw, name); !errors.Is(err, sql.ErrNoRows) {
			return id, err
		}
	}
	id := randomID()
	if err = insert(ctx, tx, id, v, now, r, p, raw, name); err != nil {
		return "", err
	}
	return id, tx.Commit()
}

// imported finds the report of v that holds the same native recording with the same profile, or returns
// sql.ErrNoRows. It compares with the stored original, so there is no second value to keep or to delete. Without a
// name every report of the recording counts, first an unnamed one.
func imported(ctx context.Context, tx *sql.Tx, v Vehicle, p battery.Profile, raw []string, name string) (string,
	error) {
	profile, err := encodeProfile(p)
	if err != nil {
		return "", err
	}
	const query = `SELECT id FROM reports WHERE vehicle=?1 AND inputs_expired IS NULL AND second_export IS NULL
AND length(first_export)=length(?2) AND first_export=?2 AND profile=?3 AND (?4='' OR name=?4)
ORDER BY name IS NOT NULL,created DESC,id LIMIT 1`
	var id string
	err = tx.QueryRowContext(ctx, query, v.Key, []byte(raw[0]), profile, name).Scan(&id)
	return id, err
}
