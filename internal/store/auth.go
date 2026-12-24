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

// Credential returns the stored password hash of v, or "" when v is unprotected.
func (s *Store) Credential(ctx context.Context, v Vehicle) (string, error) {
	var hash string
	err := s.db.QueryRowContext(ctx, "SELECT hash FROM credentials WHERE vehicle=?", v.Key).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return hash, err
}

// IssueSetupCode replaces any earlier code of v. Only its digest is stored.
func (s *Store) IssueSetupCode(ctx context.Context, v Vehicle, now time.Time) (string, error) {
	code := newCode()
	err := s.exclusive(ctx, v.Key, func(tx *sql.Tx) error {
		if err := s.deleteEnded(ctx, tx, "setup_codes", "vehicle", now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO setup_codes VALUES(?,?,?)
ON CONFLICT (vehicle) DO UPDATE SET digest=excluded.digest,expires=excluded.expires`,
			v.Key, codeDigest(code), now.Add(SetupTTL).Unix())
		return err
	})
	if err != nil {
		return "", err
	}
	return code, nil
}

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

type stmt struct {
	query string
	args  []any
}

// Enroll consumes a valid setup code, sets or replaces the password and revokes all sessions of v.
// SetupCodeValid reports whether code is an unexpired setup code for v. Enroll checks again atomically.
func (s *Store) SetupCodeValid(ctx context.Context, v Vehicle, code string, now time.Time) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, "SELECT 1 FROM setup_codes WHERE vehicle=? AND digest=? AND expires>?",
		v.Key, codeDigest(code), now.Unix()).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) Enroll(ctx context.Context, v Vehicle, code, hash string, now time.Time) (string, error) {
	var token string
	current := clock(now)
	err := s.exclusive(ctx, v.Key, func(tx *sql.Tx) (err error) {
		now := current()
		token, err = change(ctx, tx, v, now,
			stmt{"DELETE FROM setup_codes WHERE vehicle=? AND digest=? AND expires>?",
				[]any{v.Key, codeDigest(code), now.Unix()}},
			stmt{"INSERT INTO credentials VALUES(?,?) ON CONFLICT (vehicle) DO UPDATE SET hash=excluded.hash",
				[]any{v.Key, hash}})
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// SetPassword replaces current with next, or removes protection when next is empty, in a live session.
// All sessions and outstanding setup codes of v end. It returns the token of a new session.
func (s *Store) SetPassword(ctx context.Context, token string, v Vehicle, now time.Time,
	current, next string) (string, error) {
	guard := stmt{"UPDATE credentials SET hash=? WHERE vehicle=? AND hash=?", []any{next, v.Key, current}}
	if next == "" {
		guard = stmt{"DELETE FROM credentials WHERE vehicle=? AND hash=?", []any{v.Key, current}}
	}
	var fresh string
	err := s.inSession(ctx, token, v, now, func(tx *sql.Tx) (err error) {
		fresh, err = change(ctx, tx, v, now, guard, stmt{"DELETE FROM setup_codes WHERE vehicle=?", []any{v.Key}})
		return err
	})
	return fresh, err
}

// change runs guard, which must affect exactly one row, then writes, and replaces every session of v.
func change(ctx context.Context, tx *sql.Tx, v Vehicle, now time.Time, guard stmt, writes ...stmt) (string, error) {
	res, err := tx.ExecContext(ctx, guard.query, guard.args...)
	if err != nil {
		return "", err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return "", errors.Join(ErrDenied, err)
	}
	token := randomID()
	writes = append(writes, stmt{"DELETE FROM sessions WHERE vehicle=?", []any{v.Key}},
		stmt{"INSERT INTO sessions VALUES(?,?,?,?,?)",
			[]any{digest(token), v.Key, v.Suffix, now.Add(TTL).Unix(), v.VIN}})
	for _, w := range writes {
		if _, err = tx.ExecContext(ctx, w.query, w.args...); err != nil {
			return "", err
		}
	}
	return token, nil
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

// inSession runs write only while token is a live session of v, checked in the same transaction. A password change or
// a closed vehicle ends the session, so a request authorized before it is refused with ErrDenied. Every write for a
// web request goes through it. Writes without a session belong to the operator or open a session themselves.
//
// A vehicle with an owner needs a session of this account, and the account must own the vehicle now.
func (s *Store) inSession(ctx context.Context, token string, v Vehicle, now time.Time,
	write func(*sql.Tx) error) error {
	if v.Owner != "" {
		const owned = "SELECT EXISTS(SELECT 1 FROM vehicles WHERE id=? AND owner=?)"
		return s.inAccount(ctx, v.Owner, token, Account{ID: v.Owner}, now, func(tx *sql.Tx, _ time.Time) error {
			if err := allowed(tx.QueryRowContext(ctx, owned, v.Key, v.Owner)); err != nil {
				return err
			}
			return write(tx)
		})
	}
	const live = "SELECT EXISTS(SELECT 1 FROM sessions WHERE digest=? AND vehicle=? AND expires>?)"
	current := clock(now)
	return s.exclusive(ctx, v.Key, func(tx *sql.Tx) error {
		if err := allowed(tx.QueryRowContext(ctx, live, digest(token), v.Key, current().Unix())); err != nil {
			return err
		}
		return write(tx)
	})
}
