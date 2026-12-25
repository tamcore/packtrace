package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	// RoleAdmin is the role of an account that can also manage the others.
	RoleAdmin = "admin"
	// defaultLogin and defaultPassword are for the first admin. The password is shorter than MinPassword, so that
	// nobody can choose it.
	defaultLogin    = "admin"
	defaultPassword = "admin"
)

// Account is a person who signs in. The login can change and can then belong to another account. The ID stays.
type Account struct{ ID, Login, Role string }

var loginForm = regexp.MustCompile(`^[A-Za-z0-9._-]{3,32}$`)

// LoginFor returns the stored form of a typed login, or false if no account can have it.
func LoginFor(input string) (string, bool) {
	if !loginForm.MatchString(input) {
		return "", false
	}
	return strings.ToLower(input), true
}

// ErrFirstAdmin contains no value, because it is for the log.
var ErrFirstAdmin = fmt.Errorf("the first account needs a login of 3 to 32 of the characters a-z, 0-9, '.', '_' and "+
	"'-', and a password of %d to %d characters. Set both or none of them", MinPassword, MaxPassword)

// ErrOwnAdmin refuses the default password for a database with reports or battery tests, for example from a version
// without accounts. The default password would open them to everyone.
var ErrOwnAdmin = errors.New("this database has reports or battery tests but no account, so the first admin needs an " +
	"own login and password. Nothing was changed")

// CreateFirstAdmin creates an admin if no account exists. Without a login and a password it uses the default ones, but
// only for an empty database. It ignores both, also if they are invalid, when an account exists.
func (s *Store) CreateFirstAdmin(ctx context.Context, login, password string, now time.Time) error {
	var exists bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM accounts)").Scan(&exists)
	if err != nil || exists {
		return err
	}
	byDefault := login == "" && password == ""
	if byDefault {
		login, password = defaultLogin, defaultPassword
	} else {
		chosen, ok := LoginFor(login)
		if !ok || !PasswordFits(password) {
			return ErrFirstAdmin
		}
		login = chosen
	}
	hash := HashPassword(password)
	const query = `INSERT INTO accounts(id,login,role,hash,last_vehicle,created) SELECT ?,?,?,?,0,?
WHERE NOT EXISTS(SELECT 1 FROM accounts)`
	const open = "SELECT EXISTS(SELECT 1 FROM accounts) OR NOT EXISTS(SELECT 1 FROM reports) AND " +
		"NOT EXISTS(SELECT 1 FROM independent_tests)"
	return s.exclusive(ctx, everything, func(tx *sql.Tx) error {
		allowed := true
		if byDefault {
			if err := tx.QueryRowContext(ctx, open).Scan(&allowed); err != nil {
				return err
			}
		}
		if !allowed {
			return ErrOwnAdmin
		}
		_, err := tx.ExecContext(ctx, query, newReportID(), login, RoleAdmin, hash, now.UnixNano())
		return err
	})
}

// DefaultPasswordWarning returns a text for the log at each start, or "" if no admin has the default password. The text
// names no account.
func (s *Store) DefaultPasswordWarning(ctx context.Context) (string, error) {
	hashes, err := s.adminHashes(ctx)
	if err != nil {
		return "", err
	}
	for _, hash := range hashes {
		if VerifyPassword(hash, defaultPassword) {
			return "an account with all rights still has the default password, so everyone who reaches the server " +
				"can take it over. Sign in and change the password", nil
		}
	}
	return "", nil
}

func (s *Store) adminHashes(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT hash FROM accounts WHERE role=?", RoleAdmin)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var hash string
		if err = rows.Scan(&hash); err != nil {
			return nil, err
		}
		out = append(out, hash)
	}
	return out, rows.Err()
}

// AccountCredential returns the account with this login and the hash for the check of its password. For an unknown
// login the account is empty. An unknown login and an account without a password get noPassword, so that the check
// costs the same work and fails.
func (s *Store) AccountCredential(ctx context.Context, login string) (Account, string, error) {
	var a Account
	var hash string
	err := s.db.QueryRowContext(ctx, "SELECT id,login,role,hash FROM accounts WHERE login=?", login).
		Scan(&a.ID, &a.Login, &a.Role, &hash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Account{}, "", err
	}
	if hash == "" {
		hash = noPassword
	}
	return a, hash, nil
}
