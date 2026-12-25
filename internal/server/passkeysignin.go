package server

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/tamcore/packtrace/internal/store"
)

// deniedPasskey is the answer to every refused passkey, so that it tells nothing about accounts.
const deniedPasskey = "Access denied. Try the passkey again, or use your username and password."

var errPasskey = errors.New("refused passkey")

// passkeyChallenge sends a challenge without a username. The device then offers its passkeys for this site.
func (a appServer) passkeyChallenge(w http.ResponseWriter, r *http.Request) {
	options, session, err := a.keys.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		fail(w, r, passkeyOptions, "Cannot start with a passkey", err)
		return
	}
	a.begin(w, r, ceremony{SessionData: *session}, options)
}

func (a appServer) passkeySignIn(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, passkeyForm)
	if r.ParseForm() != nil {
		a.signInForm(w, r, "Invalid request", http.StatusBadRequest)
		return
	}
	c, ok := a.answered(w, r, false)
	if !ok {
		a.signInForm(w, r, deniedPasskey, http.StatusUnauthorized)
		return
	}
	remember := r.PostForm.Get("remember") != ""
	who, token, status, err := a.admitPasskey(r, c, remember)
	switch status {
	case 0:
		a.welcome(w, r, who, token, remember)
	case http.StatusInternalServerError:
		fail(w, r, storeSignIn, "Cannot sign in", err)
	case http.StatusUnauthorized:
		a.signInForm(w, r, deniedPasskey, status)
	default:
		a.signInForm(w, r, failure[status], status)
	}
}

// admitPasskey returns the same as admitAccount. A known and an unknown passkey count and answer the same.
func (a appServer) admitPasskey(r *http.Request, c ceremony, remember bool) (store.Account, string, int, error) {
	var none store.Account
	parsed, err := protocol.ParseCredentialRequestResponseBytes([]byte(r.PostForm.Get("response")))
	if err != nil {
		return none, "", http.StatusUnauthorized, nil
	}
	sum := sha256.Sum256(parsed.RawID)
	attempt := hex.EncodeToString(sum[:])
	if !a.tries.reserve(attempt, time.Now()) {
		return none, "", http.StatusTooManyRequests, nil
	}
	owner, err := a.db.PasskeyUser(r.Context(), parsed.RawID)
	if errors.Is(err, sql.ErrNoRows) {
		return none, "", http.StatusUnauthorized, nil
	}
	var user keyUser
	if err == nil {
		user, err = keyUserOf(owner)
	}
	if err != nil {
		return none, "", http.StatusInternalServerError, err
	}
	data, err := a.proved(user, c, parsed)
	if errors.Is(err, errPasskey) {
		return none, "", http.StatusUnauthorized, nil
	}
	if err != nil {
		return none, "", http.StatusInternalServerError, err
	}
	token, err := a.db.SignInWithPasskey(r.Context(), owner.Account, owner.Passkeys[0], data, remember, time.Now())
	if err != nil {
		return none, "", refused(err), err
	}
	a.tries.reset(attempt)
	return owner.Account, token, 0, nil
}

// proved checks the answer of the device and returns the credential with its new counter, or errPasskey. A counter that
// does not increase shows that somebody copied the key.
func (a appServer) proved(user keyUser, c ceremony, parsed *protocol.ParsedCredentialAssertionData) (string, error) {
	find := func(_, _ []byte) (webauthn.User, error) { return user, nil } // the package compares the handle
	_, key, err := a.keys.ValidatePasskeyLogin(find, c.SessionData, parsed)
	if err != nil || key.Authenticator.CloneWarning {
		return "", errPasskey
	}
	return kept(key)
}
