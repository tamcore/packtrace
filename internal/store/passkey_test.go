package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

const (
	passkeySchema = 14
	accountTable  = "accounts"
	insertAccount = "INSERT INTO accounts(id,login,role,hash,last_vehicle,created) "
	synthetic     = `{"synthetic":1}`
)

// withKey adds a passkey and returns the account with it.
func withKey(t *testing.T, db *Store, p person, credentialID string) PasskeyOwner {
	t.Helper()
	o, err := db.PasskeysOf(t.Context(), p.Account)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Handle) == 0 {
		o.Handle = []byte("handle of " + p.Login)
	}
	key := Passkey{Name: "Phone", CredentialID: []byte(credentialID), Credential: synthetic}
	if err = db.AddPasskey(t.Context(), p.token, o, hashOf(t, db, p.Account), key, time.Now()); err != nil {
		t.Fatal(err)
	}
	if o, err = db.PasskeyUser(t.Context(), []byte(credentialID)); err != nil || o.ID != p.ID {
		t.Fatal(o, err)
	}
	return o
}

// passkeyWrites has every method that writes a passkey.
func passkeyWrites(t *testing.T, db *Store, now time.Time) map[string]func(string) error {
	t.Helper()
	p := join(t, db, "key owner", RoleUser)
	o := withKey(t, db, p, "written")
	return map[string]func(string) error{
		"AddPasskey": func(string) error {
			next := Passkey{Name: "x", CredentialID: []byte(newReportID()), Credential: synthetic}
			return db.AddPasskey(t.Context(), p.token, o, oldHash, next, now)
		},
		"RevokePasskey": func(string) error {
			return db.RevokePasskey(t.Context(), p.token, p.Account, oldHash, o.Passkeys[0].ID, now)
		},
		"SignInWithPasskey": func(string) error {
			_, err := db.SignInWithPasskey(t.Context(), o.Account, o.Passkeys[0], synthetic, false, now)
			return err
		},
	}
}

func TestUpgradeAddsPasskeys(t *testing.T) {
	dir := t.TempDir()
	v, _ := vehicles(t)
	raw := before(t, dir, passkeySchema, v)
	o := accountWithReport(t, raw, "first", v)
	rows := func() []string { return slices.Concat(dump(t, raw, reportTable), lines(t, raw, accountRows)) }
	want := rows()
	db := openDB(t, dir)
	if !slices.Equal(rows(), want) {
		t.Error("the upgrade changed a report or an account")
	}
	got, err := db.PasskeysOf(t.Context(), Account{ID: o.account})
	if err != nil || len(got.Handle)+len(got.Passkeys) != 0 {
		t.Error(got, err)
	}
	withKey(t, db, join(t, db, "owner", RoleUser), "key")
	after := state(t, raw)
	openDB(t, dir)
	wantState(t, raw, after)
}

func TestPasskeyLimitAndUniqueness(t *testing.T) {
	db := openDB(t, t.TempDir())
	a, b := join(t, db, "first", RoleUser), join(t, db, "second", RoleUser)
	for i := range MaxPasskeys {
		withKey(t, db, a, "a"+strconv.Itoa(i))
	}
	o, err := db.PasskeysOf(t.Context(), a.Account)
	if err != nil || len(o.Passkeys) != MaxPasskeys {
		t.Fatal(len(o.Passkeys), err)
	}
	hash, now := hashOf(t, db, a.Account), time.Now()
	one := Passkey{Name: "x", CredentialID: []byte("new"), Credential: synthetic}
	if err = db.AddPasskey(t.Context(), a.token, o, hash, one, now); !errors.Is(err, ErrPasskeyLimit) {
		t.Error("limit", err)
	}
	other := PasskeyOwner{Account: b.Account, Handle: []byte("other")}
	one.CredentialID = []byte("a1")
	if err = db.AddPasskey(t.Context(), b.token, other, hashOf(t, db, b.Account), one, now); !errors.Is(err, ErrDenied) {
		t.Error("a credential of another account", err)
	}
	if left, err := db.PasskeysOf(t.Context(), b.Account); err != nil || len(left.Handle)+len(left.Passkeys) != 0 {
		t.Error("the refused key left something", left, err)
	}
	if owner, err := db.PasskeyUser(t.Context(), []byte("a1")); err != nil || owner.ID != a.ID {
		t.Error("the credential moved", err)
	}
}

// Everything that ends the right to a passkey, between its check and the new session.
func TestCheckedPasskeyThatEndsOpensNoSession(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *Store, person, PasskeyOwner) error{
		"revoked": func(t *testing.T, db *Store, p person, o PasskeyOwner) error {
			return db.RevokePasskey(t.Context(), p.token, p.Account, hashOf(t, db, p.Account), o.Passkeys[0].ID, time.Now())
		},
		"recovery": func(t *testing.T, db *Store, p person, _ PasskeyOwner) error {
			code := codeFor(t, db, join(t, db, "chief", RoleAdmin), p.ID)
			_, err := db.UseAccountCode(t.Context(), p.Account, code, "new hash", time.Now())
			return err
		},
		"deleted": func(t *testing.T, db *Store, p person, _ PasskeyOwner) error {
			return db.DeleteAccount(t.Context(), join(t, db, "chief", RoleAdmin).token, p.ID, time.Now())
		},
		"used at the same time": func(t *testing.T, db *Store, _ person, o PasskeyOwner) error {
			_, err := db.SignInWithPasskey(t.Context(), o.Account, o.Passkeys[0], `{"synthetic":2}`, false, time.Now())
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			db := openDB(t, t.TempDir())
			p := join(t, db, "owner", RoleUser)
			o := withKey(t, db, p, "key")
			if err := end(t, db, p, o); err != nil {
				t.Fatal(err)
			}
			before := lines(t, db.db, "SELECT digest FROM account_sessions")
			token, err := db.SignInWithPasskey(t.Context(), o.Account, o.Passkeys[0], `{"synthetic":3}`, false, time.Now())
			if !errors.Is(err, ErrDenied) || token != "" {
				t.Error(token != "", err)
			}
			if got := lines(t, db.db, "SELECT digest FROM account_sessions"); !slices.Equal(got, before) {
				t.Error("the sessions changed")
			}
		})
	}
}

func TestPasskeyStaysWithARoleAPasswordAndACode(t *testing.T) {
	db := openDB(t, t.TempDir())
	p, chief := join(t, db, "owner", RoleUser), join(t, db, "chief", RoleAdmin)
	o := withKey(t, db, p, "key")
	codeFor(t, db, chief, p.ID)
	hash := hashOf(t, db, p.Account)
	if _, err := db.SetAccountPassword(t.Context(), p.token, p.Account, hash, "next hash", time.Now()); err != nil {
		t.Fatal(err)
	}
	by := Acting{Token: chief.token, Checked: hashOf(t, db, chief.Account)}
	if err := db.SetRole(t.Context(), by, p.ID, RoleAdmin, time.Now()); err != nil {
		t.Fatal(err)
	}
	token, err := db.SignInWithPasskey(t.Context(), o.Account, o.Passkeys[0], synthetic, true, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if who, err := db.SignedIn(t.Context(), token, time.Now()); err != nil || who.Role != RoleAdmin {
		t.Error("the session needs the present role", who.Role, err)
	}
	if o, err = db.PasskeyUser(t.Context(), []byte("key")); err != nil || o.Passkeys[0].Used.IsZero() {
		t.Error("no last use", err)
	}
}

func TestBackupKeepsPasskeysButNoSession(t *testing.T) {
	dir := t.TempDir()
	db := openLite(t, dir)
	p := join(t, db, "owner", RoleUser)
	o := withKey(t, db, p, "key")
	file, target := filepath.Join(dir, "backup.db"), t.TempDir()
	if _, err := db.Backup(t.Context(), file); err != nil {
		t.Fatal(err)
	}
	if _, _, err := RestoreInto(t.Context(), target, file); err != nil {
		t.Fatal(err)
	}
	restored := openLite(t, target)
	if _, err := restored.SignedIn(t.Context(), p.token, time.Now()); !errors.Is(err, sql.ErrNoRows) {
		t.Error("the restore kept a session", err)
	}
	got, err := restored.PasskeyUser(t.Context(), []byte("key"))
	if err != nil || got.ID != p.ID || string(got.Handle) != string(o.Handle) || got.Passkeys[0].Credential != synthetic {
		t.Error("the passkey changed", err)
	}
}
