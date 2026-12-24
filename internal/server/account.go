package server

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// account returns the account of a live session. It ties the answer to this session and adds the account to the access
// log, so a request must call it only once. The cookie is the one of a vehicle session, so a browser has only one of
// them.
func (a appServer) account(r *http.Request) (store.Account, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil || !a.accounts {
		return store.Account{}, false
	}
	who, err := a.db.SignedIn(r.Context(), c.Value, time.Now())
	if err != nil {
		lose(r, err)
		return store.Account{}, false
	}
	a.uses(r, c.Value)
	if g := gateOf(r); g != nil {
		g.user = who
	}
	logAccount(r, who)
	return who, true
}

func logAccount(r *http.Request, who store.Account) {
	annotate(r, slog.String("account", who.ID), slog.String("username", who.Login))
}

const deniedAccount = "Access denied. Check the username and the password."

// accountRoutes are active only if the server has accounts.
func (a appServer) accountRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /sign-in", a.signInPage)
	m.HandleFunc("POST /sign-in", a.signIn)
	m.HandleFunc("POST /sign-out", a.close)
}

func (a appServer) signInPage(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.account(r); ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	a.signInForm(w, r, "", http.StatusOK)
}

func (a appServer) signInForm(w http.ResponseWriter, r *http.Request, msg string, status int) {
	a.render(w, r, ui.View{SignIn: true, Error: msg}, status)
}

// signIn never logs the login that a person typed, because it can be a password.
func (a appServer) signIn(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	if r.ParseForm() != nil {
		a.signInForm(w, r, "Invalid request", http.StatusBadRequest)
		return
	}
	remember := r.PostForm.Get("remember") != ""
	who, token, status, err := a.admitAccount(r, remember)
	if status == http.StatusInternalServerError {
		fail(w, r, storeSignIn, "Cannot sign in", err)
		return
	}
	if status != 0 {
		a.signInForm(w, r, accountFailure(status), status)
		return
	}
	logAccount(r, who)
	if err = a.revoke(r); err != nil {
		fail(w, r, storeEndSession, "Cannot sign in", err)
		return
	}
	lifetime := 0 // the browser forgets the cookie when it closes
	if remember {
		lifetime = int(store.RememberTTL.Seconds())
	}
	a.grant(w, r, token, lifetime)
}

func accountFailure(status int) string {
	if status == http.StatusUnauthorized {
		return deniedAccount
	}
	return failure[status]
}

// admitAccount returns the token of a new session. Otherwise it returns the HTTP status of the failure, with the error
// of a status 500. A known and an unknown login count, cost and answer the same. A login that no account can have
// causes no work.
func (a appServer) admitAccount(r *http.Request, remember bool) (store.Account, string, int, error) {
	var none store.Account
	login, ok := store.LoginFor(r.PostForm.Get("login"))
	if !ok {
		return none, "", http.StatusUnauthorized, nil
	}
	if !a.logins.reserve(login, time.Now()) {
		return none, "", http.StatusTooManyRequests, nil
	}
	who, hash, err := a.db.AccountCredential(r.Context(), login)
	if err != nil {
		return none, "", http.StatusInternalServerError, err
	}
	if status := a.compare(r.Context(), visitor, hash, r.PostForm.Get("password")); status != 0 {
		return none, "", status, nil
	}
	token, err := a.db.SignIn(r.Context(), who, hash, remember, time.Now())
	if errors.Is(err, store.ErrDenied) {
		return none, "", http.StatusUnauthorized, nil
	}
	if err != nil {
		return none, "", http.StatusInternalServerError, err
	}
	a.logins.reset(login)
	return who, token, 0, nil
}
