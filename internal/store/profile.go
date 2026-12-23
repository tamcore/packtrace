package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

// legacyProfile is the marker that schema 8 gives to every older report.
const (
	profileSchema = 8
	legacyProfile = `{"Provenance":"legacy"}`
)

// encodeProfile accepts only a complete profile, so that a new report can never look like a legacy one.
func encodeProfile(p battery.Profile) (string, error) {
	if p.Provenance == battery.Legacy {
		return "", errors.New("a new report needs a profile")
	}
	if err := p.Check(); err != nil {
		return "", err
	}
	data, err := json.Marshal(p)
	return string(data), err
}

func decodeProfile(data []byte) (battery.Profile, error) {
	var p battery.Profile
	if err := json.Unmarshal(data, &p); err != nil {
		return p, err
	}
	return p, p.Check()
}

// Preference returns the variant that the user remembered for future imports, or nil.
func (s *Store) Preference(ctx context.Context, v Vehicle) (*battery.Ref, error) {
	var r battery.Ref
	err := s.db.QueryRowContext(ctx, "SELECT variant,version FROM profile_preferences WHERE vehicle=?", v.Key).
		Scan(&r.ID, &r.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// Remember sets the variant for future imports of v. Stored reports keep their own profile.
func (s *Store) Remember(ctx context.Context, v Vehicle, r battery.Ref, now time.Time) error {
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO profile_preferences VALUES(?,?,?,?)",
		v.Key, r.ID, r.Version, now.UnixNano())
	return err
}

// Forget clears the preference of v and reports whether there was one.
func (s *Store) Forget(ctx context.Context, v Vehicle) (bool, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM profile_preferences WHERE vehicle=?", v.Key)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, errors.Join(err, s.checkpoint(ctx))
}
