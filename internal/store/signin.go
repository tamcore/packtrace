package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	// AccountTTL is the fixed length of an account session.
	AccountTTL = 12 * time.Hour
	// RememberTTL is the fixed length of an account session with "Remember me".
	RememberTTL = 30 * day
)

// SignIn opens a session only while the account still has the login and the hash that the caller has checked. Another
// account can have the login by now. It also deletes all account sessions that have ended.
func (s *Store) SignIn(ctx context.Context, a Account, hash string, remember bool, now time.Time) (string, error) {
	if a.ID == "" || hash == "" { // an account without a password stores an empty hash
		return "", ErrDenied
	}
	ttl := AccountTTL
	if remember {
		ttl = RememberTTL
	}
	token, current := randomID(), clock(now)
	// These rows can belong to every account, but this write has the lock of one. So it must not wait for the others.
	ended := "DELETE FROM account_sessions WHERE digest IN (SELECT digest FROM account_sessions WHERE expires<=?" +
		s.skipLocked() + ")"
	const query = "INSERT INTO account_sessions SELECT ?1,id,?2 FROM accounts WHERE id=?3 AND login=?4 AND hash=?5"
	err := s.exclusive(ctx, a.ID, func(tx *sql.Tx) error {
		now := current()
		if _, err := tx.ExecContext(ctx, ended, now.Unix()); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, query, digest(token), now.Add(ttl).Unix(), a.ID, a.Login, hash)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errors.Join(ErrDenied, err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// SignedIn returns the account of a live session with its present login and role, or sql.ErrNoRows.
func (s *Store) SignedIn(ctx context.Context, token string, now time.Time) (Account, error) {
	var a Account
	var end int64
	const query = `SELECT a.id,a.login,a.role,s.expires FROM account_sessions s JOIN accounts a ON a.id=s.account
WHERE s.digest=?`
	current := clock(now)
	err := s.db.QueryRowContext(ctx, query, digest(token)).Scan(&a.ID, &a.Login, &a.Role, &end)
	if err == nil && end <= current().Unix() {
		return Account{}, sql.ErrNoRows
	}
	return a, err
}

// SignOut ends one account session. It waits for a write that already runs in it, like Lock.
func (s *Store) SignOut(ctx context.Context, token string) error {
	var account string
	err := s.db.QueryRowContext(ctx, "SELECT account FROM account_sessions WHERE digest=?", digest(token)).Scan(&account)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.exclusive(ctx, account, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM account_sessions WHERE digest=?", digest(token))
		return err
	})
}
