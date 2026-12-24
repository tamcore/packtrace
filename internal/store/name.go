package store

import (
	"context"
	"database/sql"
	"time"
)

func nullable(name string) sql.NullString { return sql.NullString{String: name, Valid: name != ""} }

// Rename sets or, with an empty name, clears the owner's label in a live session. Result and source columns stay
// untouched.
func (s *Store) Rename(ctx context.Context, token string, v Vehicle, now time.Time, id, name string) error {
	const query = "UPDATE reports SET name=?" + ofVehicle + " AND id=?"
	return s.writeReport(ctx, token, v, now, id, query, append([]any{nullable(name)}, rowsOf(v, id)...)...)
}
