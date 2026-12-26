package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// AccountHash returns the hash for the check of the present password in a session. It finds the account by its ID,
// because another account can have the login by now.
func (s *Store) AccountHash(ctx context.Context, a Account) (string, error) {
	if err := checkUUID(a.ID); err != nil {
		return "", err
	}
	var hash string
	err := s.db.QueryRowContext(ctx, "SELECT hash FROM accounts WHERE id=?", a.ID).Scan(&hash)
	if err == nil && hash == "" {
		hash = noPassword
	}
	return hash, err
}

// AccountForCode returns the account with this login and this live code, or ErrDenied. The answer is the same for an
// unknown login. UseAccountCode checks both again, so that a wrong code causes no work for a hash before it.
func (s *Store) AccountForCode(ctx context.Context, login, code string, now time.Time) (Account, error) {
	const query = `SELECT a.id,a.login,a.role FROM accounts a JOIN account_codes c ON c.account=a.id
WHERE a.login=? AND c.digest=? AND c.expires>?`
	var a Account
	err := s.db.QueryRowContext(ctx, query, login, codeDigest(code), now.Unix()).Scan(&a.ID, &a.Login, &a.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrDenied
	}
	return a, err
}

// UseAccountCode consumes the code, stores the new password and revokes all passkeys, because the code is also the way
// back after somebody else used the account. It returns the token of the only session that is left.
func (s *Store) UseAccountCode(ctx context.Context, a Account, code, hash string, now time.Time) (string, error) {
	if a.ID == "" || hash == "" {
		return "", ErrDenied
	}
	const use = `DELETE FROM account_codes WHERE account=?1 AND digest=?2 AND expires>?3
AND EXISTS(SELECT 1 FROM accounts WHERE id=?1 AND login=?4)`
	var token string
	current := clock(now)
	err := s.exclusive(ctx, a.ID, func(tx *sql.Tx) (err error) {
		now := current()
		err = changedOne(tx.ExecContext(ctx, use, a.ID, codeDigest(code), now.Unix(), a.Login))
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE accounts SET hash=? WHERE id=?", hash, a.ID); err != nil {
			return err
		}
		if err = revokePasskeys(ctx, tx, a.ID); err != nil {
			return err
		}
		token, err = replaceAccess(ctx, tx, a.ID, now)
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

// SetAccountPassword replaces the hash that the caller has checked. The code and all sessions of the account end. It
// returns the token of a new session.
func (s *Store) SetAccountPassword(ctx context.Context, token string, a Account, checked, hash string,
	now time.Time) (string, error) {
	if checked == "" || hash == "" {
		return "", ErrDenied
	}
	var fresh string
	err := s.inAccount(ctx, a.ID, token, a, now, func(tx *sql.Tx, now time.Time) error {
		err := changedOne(tx.ExecContext(ctx, "UPDATE accounts SET hash=? WHERE id=? AND hash=?", hash, a.ID, checked))
		if err != nil {
			return err
		}
		fresh, err = replaceAccess(ctx, tx, a.ID, now)
		return err
	})
	if err != nil {
		return "", err
	}
	return fresh, nil
}

// SetOwnLogin changes the login while the hash is still the one that the caller has checked. All sessions stay. Two
// accounts can want the same login, so it keeps out all writes.
func (s *Store) SetOwnLogin(ctx context.Context, token string, a Account, checked, login string, now time.Time) error {
	return s.inAccount(ctx, everything, token, a, now, func(tx *sql.Tx, _ time.Time) error {
		// This check must be the first one. The errors of freeLogin tell which logins exist.
		if err := samePassword(ctx, tx, a.ID, checked); err != nil {
			return err
		}
		login, err := freeLogin(ctx, tx, a.ID, login)
		if err != nil {
			return err
		}
		return changedOne(tx.ExecContext(ctx, "UPDATE accounts SET login=? WHERE id=?", login, a.ID))
	})
}

// SignOutEverywhere ends all sessions of the account, also this one.
func (s *Store) SignOutEverywhere(ctx context.Context, token string, a Account, now time.Time) error {
	return s.inAccount(ctx, a.ID, token, a, now, func(tx *sql.Tx, _ time.Time) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM account_sessions WHERE account=?", a.ID)
		return err
	})
}

// inAccount runs write only while token is a live session of a, checked in the same transaction with the time after
// the wait for the lock.
func (s *Store) inAccount(ctx context.Context, lock, token string, a Account, now time.Time,
	write func(*sql.Tx, time.Time) error) error {
	if a.ID == "" {
		return ErrDenied
	}
	current := clock(now)
	return s.exclusive(ctx, lock, func(tx *sql.Tx) error {
		now := current()
		if err := liveAccount(ctx, tx, token, a.ID, now); err != nil {
			return err
		}
		return write(tx, now)
	})
}

func liveAccount(ctx context.Context, tx *sql.Tx, token, account string, now time.Time) error {
	const query = "SELECT EXISTS(SELECT 1 FROM account_sessions WHERE digest=? AND account=? AND expires>?)"
	return allowed(tx.QueryRowContext(ctx, query, digest(token), account, now.Unix()))
}

// allowed returns ErrDenied if the row is false.
func allowed(row *sql.Row) error {
	var ok bool
	if err := row.Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrDenied
	}
	return nil
}

// changedOne returns ErrDenied if a statement did not change exactly one row.
func changedOne(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(ErrDenied, err)
	}
	return nil
}

// replaceAccess ends all access to an account and opens one session.
func replaceAccess(ctx context.Context, tx *sql.Tx, account string, now time.Time) (string, error) {
	if err := endAccess(ctx, tx, account); err != nil {
		return "", err
	}
	token := randomID()
	_, err := tx.ExecContext(ctx, "INSERT INTO account_sessions VALUES(?,?,?)", digest(token), account,
		now.Add(AccountTTL).Unix())
	return token, err
}

// endAccess deletes the code and all sessions of an account.
func endAccess(ctx context.Context, tx *sql.Tx, account string) error {
	for _, table := range []string{"account_codes", "account_sessions"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE account=?", account); err != nil {
			return err
		}
	}
	return nil
}
