package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// linkKey starts the key of a public report. No VIN digest and no vehicle ID has this form.
const linkKey = "link:"

// NewLink returns the secret part of the address of a public report.
func NewLink() string { return randomID() }

// LinkFor returns the place of the public report with this link. Only the digest of the link is stored.
func LinkFor(link string) Vehicle { return Vehicle{Key: linkKey + digest(linkKey+link)} }

// Public reports whether v is the place of a public report. Everyone with its link can open it.
func (v Vehicle) Public() bool { return strings.HasPrefix(v.Key, linkKey) }

// Publish saves an upload of a visitor under a link. Another attempt with the same link and Attempt saves nothing.
func (s *Store) Publish(ctx context.Context, link string, now time.Time, u Upload) error {
	v := LinkFor(link)
	_, err := s.save(ctx, v, now, []Upload{u}, func(write func(*sql.Tx) error) error {
		return s.exclusive(ctx, v.lock(), write)
	})
	return err
}

// Linked returns the ID of the public report with this link, or sql.ErrNoRows.
func (s *Store) Linked(ctx context.Context, link string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, "SELECT id FROM reports"+ofVehicle, rowsOf(LinkFor(link))...).Scan(&id)
	return id, err
}
