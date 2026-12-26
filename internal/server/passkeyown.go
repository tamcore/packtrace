package server

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/tamcore/packtrace/internal/report"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	savedPasskey   = "passkey"
	savedRevoked   = "revoked"
	handleLength   = 64
	namelessKey    = "Enter a name for the passkey, for example the device."
	defaultFirst   = "Change the default password first. Then add a passkey."
	enoughPasskeys = "This account has the largest number of passkeys. Revoke one first."
	stalePasskey   = "This took too long, or the session changed. No passkey was added. Try again."
	refusedPasskey = "The answer of the device is not valid here. No passkey was added. Try again."
)

// enrollment is what the session proved before the device made a key.
type enrollment struct {
	user                   keyUser
	binding, checked, name string
}

// newPasskey checks the present password and sends the options for a new passkey.
func (a appServer) newPasskey(w http.ResponseWriter, r *http.Request) {
	who, ok := a.owned(w, r)
	if !ok {
		return
	}
	refuse := func(msg string, status int) { http.Error(w, msg, status) }
	name, err := report.Name(r.PostForm.Get("name"))
	if err != nil {
		refuse(err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if name == "" {
		refuse(namelessKey, http.StatusUnprocessableEntity)
		return
	}
	hash := a.present(w, r, who, refuse)
	if hash == "" {
		return
	}
	if store.IsDefaultPassword(r.PostForm.Get("current")) {
		refuse(defaultFirst, http.StatusForbidden)
		return
	}
	owner, err := a.db.PasskeysOf(r.Context(), who)
	if err != nil {
		fail(w, r, storePasskeys, "Cannot read the passkeys", err)
		return
	}
	if len(owner.Passkeys) >= store.MaxPasskeys {
		refuse(enoughPasskeys, http.StatusConflict)
		return
	}
	if len(owner.Handle) == 0 {
		owner.Handle = make([]byte, handleLength)
		rand.Read(owner.Handle)
	}
	user, err := keyUserOf(owner)
	if err != nil {
		fail(w, r, storePasskeys, "Cannot read the passkeys", err)
		return
	}
	options, session, err := a.keys.BeginRegistration(user, webauthn.WithExclusions(user.list.CredentialDescriptors()))
	if err != nil {
		fail(w, r, passkeyOptions, "Cannot start with a passkey", err)
		return
	}
	a.begin(w, r, ceremony{SessionData: *session, own: &enrollment{user, binding(r), hash, name}}, options)
}

// addPasskey stores the key that the device made for newPasskey, in the same session.
func (a appServer) addPasskey(w http.ResponseWriter, r *http.Request) {
	who, ok := a.ownedWithin(w, r, passkeyForm)
	if !ok {
		return
	}
	c, ok := a.answered(w, r, true)
	if !ok || c.own.binding != binding(r) || c.own.user.ID != who.ID {
		a.ownForm(w, r, stalePasskey, http.StatusConflict)
		return
	}
	var key *webauthn.Credential
	parsed, err := protocol.ParseCredentialCreationResponseBytes([]byte(r.PostForm.Get("response")))
	if err == nil {
		key, err = a.keys.CreateCredential(c.own.user, c.SessionData, parsed)
	}
	if err != nil {
		a.ownForm(w, r, refusedPasskey, http.StatusUnprocessableEntity)
		return
	}
	data, err := kept(key)
	if err != nil {
		fail(w, r, passkeyOptions, "Cannot save the passkey", err)
		return
	}
	err = a.db.AddPasskey(r.Context(), session(r), c.own.user.PasskeyOwner, c.own.checked,
		store.Passkey{Name: c.own.name, CredentialID: key.ID, Credential: data}, time.Now())
	if errors.Is(err, store.ErrPasskeyLimit) {
		a.ownForm(w, r, enoughPasskeys, http.StatusConflict)
		return
	}
	if writeFailed(w, r, storePasskeyWrite, err, "Cannot save the passkey") {
		return
	}
	http.Redirect(w, r, accountPath+"?saved="+savedPasskey, http.StatusSeeOther)
}

// revokePasskey gets the ID from the form, because an address is in the log.
func (a appServer) revokePasskey(w http.ResponseWriter, r *http.Request) {
	who, ok := a.owned(w, r)
	if !ok {
		return
	}
	hash := a.present(w, r, who, func(msg string, status int) { a.ownForm(w, r, msg, status) })
	if hash == "" {
		return
	}
	err := a.db.RevokePasskey(r.Context(), session(r), who, hash, r.PostForm.Get("id"), time.Now())
	if errors.Is(err, sql.ErrNoRows) {
		a.ownForm(w, r, "Your account does not have this passkey any more.", http.StatusNotFound)
		return
	}
	if writeFailed(w, r, storePasskeyWrite, err, "Cannot revoke the passkey") {
		return
	}
	http.Redirect(w, r, accountPath+"?saved="+savedRevoked, http.StatusSeeOther)
}
