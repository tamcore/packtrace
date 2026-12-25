package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"errors"
	"strings"
	"time"
)

// ErrDenied hides whether a code, password or concurrent change caused the rejection.
var ErrDenied = errors.New("credentials rejected")

const SetupTTL = 24 * time.Hour

// newCode returns 80 random bits in a form that a person can type.
func newCode() string {
	var buf [10]byte
	rand.Read(buf[:])
	code := base32.StdEncoding.EncodeToString(buf[:])
	return code[:4] + "-" + code[4:8] + "-" + code[8:12] + "-" + code[12:]
}

func codeDigest(code string) string {
	return digest("setup:" + strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code)))
}

// writeReport runs a statement in a live session. It returns sql.ErrNoRows if the statement finds no report.
func (s *Store) writeReport(ctx context.Context, token string, v Vehicle, now time.Time, id, query string,
	args ...any) error {
	return s.inSession(ctx, token, v, now, func(tx *sql.Tx) error {
		if err := checkUUID(id); err != nil {
			return err
		}
		return found(tx.ExecContext(ctx, query, args...))
	})
}

// inSession runs write only while token is a live session of the owner of v, and the account owns the vehicle now. Both
// are checked in the same transaction. A new password or a sign-out ends the session, so a request authorized before it
// is refused with ErrDenied. Every write for a web request goes through it. Writes without a session belong to the
// operator, to a visitor or open a session themselves.
func (s *Store) inSession(ctx context.Context, token string, v Vehicle, now time.Time,
	write func(*sql.Tx) error) error {
	const owned = "SELECT EXISTS(SELECT 1 FROM vehicles WHERE id=? AND owner=?)"
	return s.inAccount(ctx, v.Owner, token, Account{ID: v.Owner}, now, func(tx *sql.Tx, _ time.Time) error {
		if err := allowed(tx.QueryRowContext(ctx, owned, v.Key, nullable(v.Owner))); err != nil {
			return err
		}
		return write(tx)
	})
}
