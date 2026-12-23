package store

import (
	"context"
	"database/sql"
)

func nullable(name string) sql.NullString { return sql.NullString{String: name, Valid: name != ""} }

// Rename sets or, with an empty name, clears the owner's label. Result and source columns stay untouched.
func (s *Store) Rename(ctx context.Context, v Vehicle, id, name string) error {
	res, err := s.db.ExecContext(ctx, "UPDATE reports SET name=? WHERE id=? AND vehicle=?", nullable(name), id, v.Key)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
