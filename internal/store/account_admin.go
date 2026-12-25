package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

// RoleUser is the role of an account that has only its own data.
const RoleUser = "user"

var (
	ErrLogin      = errors.New("a login has 3 to 32 of the characters a-z, 0-9, '.', '_' and '-'")
	ErrLoginTaken = errors.New("another account has this login")
	// ErrSameRole says that the account already has the role. Its sessions and its code stay.
	ErrSameRole = errors.New("the account already has this role")
	// ErrPresentPassword refuses to give the access of an admin without Acting.Checked.
	ErrPresentPassword = errors.New("the access of an admin needs the present password of the acting admin")
	// ErrLastAdmin refuses a change after which no admin with a password remains.
	ErrLastAdmin = errors.New("no other admin has set a password")
)

// Acting is the admin who changes an account. Checked is the hash of the present password that the caller has checked,
// or "" without a check. Without it, a stolen session could create or take over an admin and keep its access.
type Acting struct{ Token, Checked string }

// AddAccount creates an account without a password and returns it with its first code. An admin needs by.Checked. The
// token must be a session of an admin, as for all methods that change another account.
func (s *Store) AddAccount(ctx context.Context, by Acting, login, role string, now time.Time) (Account, string, error) {
	a, code := Account{ID: newReportID(), Role: role}, newCode()
	err := s.asAdmin(ctx, by.Token, now, func(tx *sql.Tx, now time.Time) (err error) {
		if err = by.mayGive(ctx, tx, role); err != nil {
			return err
		}
		if a.Login, err = freeLogin(ctx, tx, a.ID, login); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO accounts(id,login,role,hash,last_vehicle,created) VALUES(?,?,?,'',0,?)",
			a.ID, a.Login, a.Role, now.UnixNano()); err != nil {
			return err
		}
		return storeCode(ctx, tx, code, now, "id=?", a.ID)
	})
	if err != nil {
		return Account{}, "", err
	}
	return a, code, nil
}

// IssueAccountCode replaces the earlier code of an account. The password and the sessions stay until the code is used.
// The code of an admin needs by.Checked.
func (s *Store) IssueAccountCode(ctx context.Context, by Acting, id string, now time.Time) (string, error) {
	if err := checkUUID(id); err != nil {
		return "", err
	}
	code := newCode()
	err := s.asAdmin(ctx, by.Token, now, func(tx *sql.Tx, now time.Time) error {
		role, err := roleOf(ctx, tx, id)
		if err != nil {
			return err
		}
		if err = by.mayGive(ctx, tx, role); err != nil {
			return err
		}
		return storeCode(ctx, tx, code, now, "id=?", id)
	})
	if err != nil {
		return "", err
	}
	return code, nil
}

// IssueAdminCode is for the operator and needs no session. It returns sql.ErrNoRows if no admin has the login.
func (s *Store) IssueAdminCode(ctx context.Context, login string, now time.Time) (string, error) {
	code, current := newCode(), clock(now)
	err := s.exclusive(ctx, everything, func(tx *sql.Tx) error {
		return storeCode(ctx, tx, code, current(), "login=? AND role='admin'", login)
	})
	if err != nil {
		return "", err
	}
	return code, nil
}

// storeCode stores the digest for the account that where selects, or returns sql.ErrNoRows.
func storeCode(ctx context.Context, tx *sql.Tx, code string, now time.Time, where, arg string) error {
	return found(tx.ExecContext(ctx, "INSERT INTO account_codes SELECT id,?,? FROM accounts WHERE "+where+
		" ON CONFLICT (account) DO UPDATE SET digest=excluded.digest,expires=excluded.expires",
		codeDigest(code), now.Add(SetupTTL).Unix(), arg))
}

// SetLogin changes the login of an account. Its sessions and its code stay.
func (s *Store) SetLogin(ctx context.Context, token, id, login string, now time.Time) error {
	if err := checkUUID(id); err != nil {
		return err
	}
	return s.asAdmin(ctx, token, now, func(tx *sql.Tx, _ time.Time) error {
		login, err := freeLogin(ctx, tx, id, login)
		if err != nil {
			return err
		}
		return found(tx.ExecContext(ctx, "UPDATE accounts SET login=? WHERE id=?", login, id))
	})
}

// freeLogin returns the stored form of a login that no other account has. It needs the lock everything.
func freeLogin(ctx context.Context, tx *sql.Tx, id, input string) (string, error) {
	login, ok := LoginFor(input)
	if !ok {
		return "", ErrLogin
	}
	var taken bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM accounts WHERE login=? AND id<>?)", login, id).Scan(&taken)
	if err != nil {
		return "", err
	}
	if taken {
		return "", ErrLoginTaken
	}
	return login, nil
}

// SetRole changes the role and ends the sessions and the code of the account. The role of an admin needs by.Checked.
func (s *Store) SetRole(ctx context.Context, by Acting, id, role string, now time.Time) error {
	return s.changeAccess(ctx, by, id, role, now, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE accounts SET role=? WHERE id=?", role, id)
		return err
	})
}

// DeleteAccount deletes an account with its sessions, its code and its passkeys. Its vehicles, reports and all other
// data stay without an owner, so that only admins see them.
func (s *Store) DeleteAccount(ctx context.Context, token, id string, now time.Time) error {
	return s.changeAccess(ctx, Acting{Token: token}, id, "", now, func(tx *sql.Tx) error {
		if err := errors.Join(removeOwner(ctx, tx, id), revokePasskeys(ctx, tx, id)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM accounts WHERE id=?", id)
		return err
	})
}

// changeAccess ends all access of the account and runs change. It returns ErrSameRole if the account already has the
// role, and ErrLastAdmin if no admin with a password would be left. Then nothing changes.
func (s *Store) changeAccess(ctx context.Context, by Acting, id, role string, now time.Time,
	change func(*sql.Tx) error) error {
	if err := checkUUID(id); err != nil {
		return err
	}
	return s.asAdmin(ctx, by.Token, now, func(tx *sql.Tx, _ time.Time) error {
		present, err := roleOf(ctx, tx, id)
		if err != nil {
			return err
		}
		if present == role {
			return ErrSameRole
		}
		if err = by.mayGive(ctx, tx, role); err != nil {
			return err
		}
		if err = endAccess(ctx, tx, id); err != nil {
			return err
		}
		if err = change(tx); err != nil {
			return err
		}
		return adminLeft(ctx, tx)
	})
}

func roleOf(ctx context.Context, tx *sql.Tx, id string) (string, error) {
	var role string
	err := tx.QueryRowContext(ctx, "SELECT role FROM accounts WHERE id=?", id).Scan(&role)
	return role, err
}

// mayGive checks the present password again if the change gives a person the access of an admin.
func (by Acting) mayGive(ctx context.Context, tx *sql.Tx, role string) error {
	if role != RoleAdmin {
		return nil
	}
	if by.Checked == "" {
		return ErrPresentPassword
	}
	const query = `SELECT EXISTS(SELECT 1 FROM account_sessions s JOIN accounts a ON a.id=s.account
WHERE s.digest=? AND a.hash=?)`
	return allowed(tx.QueryRowContext(ctx, query, digest(by.Token), by.Checked))
}

func adminLeft(ctx context.Context, tx *sql.Tx) error {
	const query = "SELECT EXISTS(SELECT 1 FROM accounts WHERE role='admin' AND hash<>'')"
	var left bool
	if err := tx.QueryRowContext(ctx, query).Scan(&left); err != nil {
		return err
	}
	if !left {
		return ErrLastAdmin
	}
	return nil
}

func removeOwner(ctx context.Context, tx *sql.Tx, id string) error {
	reports, err := reportsOf(ctx, tx, id)
	if err != nil {
		return err
	}
	// One statement for all reports makes SQLite keep every changed page in memory until its end.
	for _, report := range reports {
		if _, err = tx.ExecContext(ctx, "UPDATE reports SET owner=NULL WHERE id=?", report); err != nil {
			return err
		}
	}
	for _, table := range append(slices.Clone(replacedTables), "vehicles") {
		if _, err = tx.ExecContext(ctx, "UPDATE "+table+" SET owner=NULL WHERE owner=?", id); err != nil {
			return err
		}
	}
	return nil
}

func reportsOf(ctx context.Context, tx *sql.Tx, owner string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM reports WHERE owner=?", owner)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// asAdmin runs write only while token is a live session of an account that is an admin now. It keeps out all other
// writes, because the changed account is not the one of the session.
func (s *Store) asAdmin(ctx context.Context, token string, now time.Time,
	write func(*sql.Tx, time.Time) error) error {
	const query = `SELECT EXISTS(SELECT 1 FROM account_sessions s JOIN accounts a ON a.id=s.account
WHERE s.digest=? AND s.expires>? AND a.role='admin')`
	current := clock(now)
	return s.exclusive(ctx, everything, func(tx *sql.Tx) error {
		now := current()
		if err := allowed(tx.QueryRowContext(ctx, query, digest(token), now.Unix())); err != nil {
			return err
		}
		return write(tx, now)
	})
}
