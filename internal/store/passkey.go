package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"time"
)

const passkeyTable = "account_passkeys"

// MaxPasskeys limits the passkeys of one account.
const MaxPasskeys = 20

// ErrPasskeyLimit refuses one more passkey.
var ErrPasskeyLimit = errors.New("the account has the largest number of passkeys")

// Passkey is a public key of an account. Credential is the JSON of the package that checks it.
type Passkey struct {
	ID, Name     string
	CredentialID []byte
	Credential   string
	Created      time.Time
	Used         time.Time // zero before the first sign-in
}

// PasskeyOwner is an account with the handle that its passkeys know, which is empty before the first one.
type PasskeyOwner struct {
	Account
	Handle   []byte
	Passkeys []Passkey
}

var b64url = base64.RawURLEncoding

// IsDefaultPassword reports whether this is the public password of the first admin.
func IsDefaultPassword(password string) bool { return password == defaultPassword }

// PasskeysOf returns the passkeys of an account, the oldest first.
func (s *Store) PasskeysOf(ctx context.Context, a Account) (PasskeyOwner, error) {
	if err := checkUUID(a.ID); err != nil {
		return PasskeyOwner{}, err
	}
	return s.passkeys(ctx, " WHERE a.id=?", a.ID)
}

// PasskeyUser returns the account of a credential with only this passkey, or sql.ErrNoRows.
func (s *Store) PasskeyUser(ctx context.Context, credentialID []byte) (PasskeyOwner, error) {
	o, err := s.passkeys(ctx, " WHERE p.credential_id=?", b64url.EncodeToString(credentialID))
	if err == nil && len(o.Passkeys) != 1 {
		err = sql.ErrNoRows
	}
	return o, err
}

func (s *Store) passkeys(ctx context.Context, where, arg string) (PasskeyOwner, error) {
	const query = `SELECT a.id,a.login,a.role,coalesce(a.handle,''),p.id,p.name,p.credential_id,p.credential,
p.created,p.used
FROM accounts a LEFT JOIN account_passkeys p ON p.account=a.id`
	var o PasskeyOwner
	err := s.query(ctx, query+where+" ORDER BY p.created,p.id", func(row scanner) error {
		var handle string
		var id, name, credentialID, credential sql.NullString
		var created, used sql.NullInt64
		err := row.Scan(&o.ID, &o.Login, &o.Role, &handle, &id, &name, &credentialID, &credential, &created, &used)
		if err != nil {
			return err
		}
		if o.Handle, err = b64url.DecodeString(handle); err != nil || !id.Valid {
			return err
		}
		p := Passkey{ID: id.String, Name: name.String, Credential: credential.String,
			Created: time.Unix(created.Int64, 0).UTC()}
		if used.Valid {
			p.Used = time.Unix(used.Int64, 0).UTC()
		}
		p.CredentialID, err = b64url.DecodeString(credentialID.String)
		o.Passkeys = append(o.Passkeys, p)
		return err
	}, arg)
	if err == nil && o.ID == "" {
		err = sql.ErrNoRows
	}
	return o, err
}

// samePassword returns ErrDenied if checked is not the present hash of the account.
func samePassword(ctx context.Context, tx *sql.Tx, account, checked string) error {
	if checked == "" {
		return ErrDenied
	}
	const same = "SELECT EXISTS(SELECT 1 FROM accounts WHERE id=? AND hash=?)"
	return allowed(tx.QueryRowContext(ctx, same, account, checked))
}

// AddPasskey stores a new passkey in the session that started with it, while the hash is still the one that the caller
// has checked. The handle must be the one of the account, or a new one before its first passkey.
func (s *Store) AddPasskey(ctx context.Context, token string, o PasskeyOwner, checked string, p Passkey,
	now time.Time) error {
	if len(o.Handle) == 0 || len(p.CredentialID) == 0 {
		return ErrDenied
	}
	return s.inAccount(ctx, o.ID, token, o.Account, now, func(tx *sql.Tx, now time.Time) error {
		if err := samePassword(ctx, tx, o.ID, checked); err != nil {
			return err
		}
		const name = "UPDATE accounts SET handle=?1 WHERE id=?2 AND (handle IS NULL OR handle=?1)"
		if err := changedOne(tx.ExecContext(ctx, name, b64url.EncodeToString(o.Handle), o.ID)); err != nil {
			return err
		}
		var n int
		const count = "SELECT count(*) FROM account_passkeys WHERE account=?"
		if err := tx.QueryRowContext(ctx, count, o.ID).Scan(&n); err != nil {
			return err
		}
		if n >= MaxPasskeys {
			return ErrPasskeyLimit
		}
		const add = `INSERT INTO account_passkeys(id,account,credential_id,credential,name,created) VALUES(?,?,?,?,?,?)
ON CONFLICT (credential_id) DO NOTHING`
		return changedOne(tx.ExecContext(ctx, add, randomID(), o.ID, b64url.EncodeToString(p.CredentialID), p.Credential,
			p.Name, now.Unix()))
	})
}

// RevokePasskey deletes a passkey of the account while the hash is still the one that the caller has checked. It
// returns sql.ErrNoRows for every other ID.
func (s *Store) RevokePasskey(ctx context.Context, token string, a Account, checked, id string, now time.Time) error {
	if err := checkRandomID(id); err != nil {
		return err
	}
	return s.inAccount(ctx, a.ID, token, a, now, func(tx *sql.Tx, _ time.Time) error {
		if err := samePassword(ctx, tx, a.ID, checked); err != nil {
			return err
		}
		return found(tx.ExecContext(ctx, "DELETE FROM account_passkeys WHERE id=? AND account=?", id, a.ID))
	})
}

// SignInWithPasskey opens a session only while the account still has the passkey that the caller has checked. It keeps
// credential, which has the new counter of the authenticator.
func (s *Store) SignInWithPasskey(ctx context.Context, a Account, p Passkey, credential string, remember bool,
	now time.Time) (string, error) {
	const use = "UPDATE account_passkeys SET credential=?,used=? WHERE id=? AND account=? AND credential=?"
	return s.openAccount(ctx, a, remember, now, func(tx *sql.Tx, now time.Time) error {
		return changedOne(tx.ExecContext(ctx, use, credential, now.Unix(), p.ID, a.ID, p.Credential))
	})
}

func revokePasskeys(ctx context.Context, tx *sql.Tx, account string) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM account_passkeys WHERE account=?", account)
	return err
}
