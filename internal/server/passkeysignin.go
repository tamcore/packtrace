package server

import (
	"database/sql"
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
	cookie := ""
	if err == nil {
		cookie, err = a.ceremonies.seal(*session)
	}
	a.begin(w, r, cookie, options, err)
}

func (a appServer) passkeySignIn(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, passkeyForm)
	if r.ParseForm() != nil {
		a.signInForm(w, r, "Invalid request", http.StatusBadRequest)
		return
	}
	c, ok := a.ceremonies.open(a.answered(w, r), time.Now())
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
	default:
		a.signInForm(w, r, deniedPasskey, status)
	}
}

// admitPasskey returns the same as admitAccount. Every refused passkey gets the same status. Only known ones count and
// use up the challenge, so that invented ones cannot fill the memory.
func (a appServer) admitPasskey(r *http.Request, c webauthn.SessionData, remember bool) (store.Account, string, int,
	error) {
	var none store.Account
	parsed, err := protocol.ParseCredentialRequestResponseBytes([]byte(r.PostForm.Get("response")))
	if err != nil {
		return none, "", http.StatusUnauthorized, nil
	}
	owner, err := a.db.PasskeyUser(r.Context(), parsed.RawID)
	if errors.Is(err, sql.ErrNoRows) {
		return none, "", http.StatusUnauthorized, nil
	}
	if err == nil && !a.spend(owner.Passkeys[0].ID, c, time.Now()) {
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
	return owner.Account, token, 0, nil
}

// spend uses up the challenge for an attempt with a stored passkey, before the check of its signature. A success does
// not start the counter again. It allows maxFailures attempts with each of at most maxCounted passkeys in a minute, so
// it also bounds the signatures to check and the used challenges to keep.
func (a appServer) spend(passkey string, c webauthn.SessionData, now time.Time) bool {
	return a.tries.reserve(passkey, now) && a.ceremonies.use(c, now)
}

// proved checks the answer of the device and returns the credential with its new counter, or errPasskey. A counter that
// does not increase shows that somebody copied the key.
func (a appServer) proved(user keyUser, c webauthn.SessionData,
	parsed *protocol.ParsedCredentialAssertionData) (string, error) {
	find := func(_, _ []byte) (webauthn.User, error) { return user, nil } // the package compares the handle
	_, key, err := a.keys.ValidatePasskeyLogin(find, c, parsed)
	if err != nil || key.Authenticator.CloneWarning {
		return "", errPasskey
	}
	return kept(key)
}
