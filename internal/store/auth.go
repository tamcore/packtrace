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
	var buf [10]byte
	rand.Read(buf[:])
	code := base32.StdEncoding.EncodeToString(buf[:])
	if _, err := s.db.ExecContext(ctx, "DELETE FROM setup_codes WHERE expires<=?", now.Unix()); err != nil {
		return "", err
	}
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO setup_codes VALUES(?,?,?)",
		v.Key, codeDigest(code), now.Add(SetupTTL).Unix())
	return code[:4] + "-" + code[4:8] + "-" + code[8:12] + "-" + code[12:], err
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
	return s.change(ctx, v, now,
		stmt{"DELETE FROM setup_codes WHERE vehicle=? AND digest=? AND expires>?",
			[]any{v.Key, codeDigest(code), now.Unix()}},
		stmt{"INSERT OR REPLACE INTO credentials VALUES(?,?)", []any{v.Key, hash}})
}

// SetPassword replaces current with next, or removes protection when next is empty.
// All sessions and outstanding setup codes of v end.
func (s *Store) SetPassword(ctx context.Context, v Vehicle, current, next string, now time.Time) (string, error) {
	guard := stmt{"UPDATE credentials SET hash=? WHERE vehicle=? AND hash=?", []any{next, v.Key, current}}
	if next == "" {
		guard = stmt{"DELETE FROM credentials WHERE vehicle=? AND hash=?", []any{v.Key, current}}
	}
	return s.change(ctx, v, now, guard, stmt{"DELETE FROM setup_codes WHERE vehicle=?", []any{v.Key}})
}

// change runs guard, which must affect exactly one row, then writes, and replaces every session of v.
func (s *Store) change(ctx context.Context, v Vehicle, now time.Time, guard stmt, writes ...stmt) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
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
	return token, tx.Commit()
}

// inSession runs write only while token is a live session of v, checked in the same transaction. A password change or
// a closed vehicle ends the session, so a request authorized before it is refused with ErrDenied.
func (s *Store) inSession(ctx context.Context, token string, v Vehicle, now time.Time,
	write func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var live bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sessions WHERE digest=? AND vehicle=? AND expires>?)",
		digest(token), v.Key, now.Unix()).Scan(&live); err != nil {
		return err
	}
	if !live {
		return ErrDenied
	}
	if err = write(tx); err != nil {
		return err
	}
	return tx.Commit()
}
