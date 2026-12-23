package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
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
	id, exists := randomID(), false
	if r.Native != nil {
		if id, exists, err = nativeID(ctx, tx, v, p, raw, name); err != nil || exists {
			return id, err
		}
	}
	if err = insert(ctx, tx, id, v, now, r, p, raw, name); err != nil {
		return "", err
	}
	return id, tx.Commit()
}

// nativeID derives the report ID from the import and reports whether v has that report. An equal ID of another vehicle
// makes the insert fail. A report whose original
// file was removed does not count, because the user wants a report that can be recalculated.
func nativeID(ctx context.Context, tx *sql.Tx, v Vehicle, p battery.Profile, raw []string, name string) (string, bool,
	error) {
	profile, err := encodeProfile(p)
	if err != nil {
		return "", false, err
	}
	id := strings.Join([]string{"import", v.Key, profile, name, digest(strings.Join(raw, "\x00"))}, "\x00")
	for {
		id = digest(id)[:len(randomID())]
		var expired bool
		err = tx.QueryRowContext(ctx, "SELECT inputs_expired IS NOT NULL FROM reports WHERE id=? AND vehicle=?", id,
			v.Key).Scan(&expired)
		if errors.Is(err, sql.ErrNoRows) {
			return id, false, nil
		}
		if err != nil || !expired {
			return id, err == nil, err
		}
	}
}
