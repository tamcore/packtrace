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
	const same = "SELECT EXISTS(SELECT 1 FROM accounts WHERE id=? AND login=? AND hash=?)"
	return s.openAccount(ctx, a, remember, now, func(tx *sql.Tx, _ time.Time) error {
		return allowed(tx.QueryRowContext(ctx, same, a.ID, a.Login, hash))
	})
}

// openAccount opens a session if check allows it in the same transaction.
func (s *Store) openAccount(ctx context.Context, a Account, remember bool, now time.Time,
	check func(*sql.Tx, time.Time) error) (string, error) {
	ttl := AccountTTL
	if remember {
		ttl = RememberTTL
	}
	token, current := randomID(), clock(now)
	err := s.exclusive(ctx, a.ID, func(tx *sql.Tx) error {
		now := current()
		if err := s.deleteEnded(ctx, tx, "account_sessions", "digest", now); err != nil {
			return err
		}
		if err := check(tx, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO account_sessions VALUES(?,?,?)", digest(token), a.ID,
			now.Add(ttl).Unix())
		return err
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
