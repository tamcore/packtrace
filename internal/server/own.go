package server

import (
	"errors"
	"net/http"
	"time"

	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

const (
	accountPath = "/account"
	deniedCode  = "Access denied. Check the username and the one-time code."
	deniedOwn   = "The present password is wrong. Nothing changed."
	savedLogin  = "username"
	savedPass   = "password"
)

// ownRoutes are for the account of the session, and for a person with a one-time code.
func (a appServer) ownRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /account", a.ownPage)
	m.HandleFunc("POST /account/username", a.newLogin)
	m.HandleFunc("POST /account/password", a.newOwnPassword)
	m.HandleFunc("POST /account/sign-out", a.signOutEverywhere)
	m.HandleFunc("GET /code", a.codePage)
	m.HandleFunc("POST /code", a.useCode)
}

func (a appServer) ownPage(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.account(r); !ok {
		http.Redirect(w, r, signInAddress, http.StatusSeeOther)
		return
	}
	a.ownForm(w, r, "", http.StatusOK)
}

func (a appServer) ownForm(w http.ResponseWriter, r *http.Request, msg string, status int) {
	saved := ""
	if r.Method == http.MethodGet {
		saved = map[string]string{savedLogin: "The username was changed. Use the new one the next time that you sign in.",
			savedPass:    "The password was changed. All other sessions of this account have ended.",
			savedPasskey: "The passkey was added. You can sign in with it now.",
			savedRevoked: "The passkey was revoked. It cannot sign in any more."}[r.URL.Query().Get("saved")]
	}
	page := ui.View{Page: ui.PageAccount, Binding: binding(r), Error: msg, Saved: saved}
	if a.keys != nil {
		owner, err := a.db.PasskeysOf(r.Context(), gateOf(r).user)
		if err != nil {
			fail(w, r, storePasskeys, "Cannot read the passkeys", err)
			return
		}
		page.Passkeys = owner.Passkeys
	}
	a.render(w, r, page, status)
}

// owned checks the session, size and binding of a form of the account.
func (a appServer) owned(w http.ResponseWriter, r *http.Request) (store.Account, bool) {
	return a.ownedWithin(w, r, formLimit)
}

func (a appServer) ownedWithin(w http.ResponseWriter, r *http.Request, size int64) (store.Account, bool) {
	who, ok := a.account(r)
	if !ok {
		http.Error(w, signInAgain, http.StatusUnauthorized)
		return who, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, size)
	if r.ParseForm() != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return who, false
	}
	return who, sameSession(w, r)
}

// present checks the present password. It returns the hash for the write, or "" after it has answered the request. It
// answers a refused password with form.
func (a appServer) present(w http.ResponseWriter, r *http.Request, who store.Account,
	form func(msg string, status int)) string {
	if !a.own.reserve(who.ID, time.Now()) {
		form(busy, http.StatusTooManyRequests)
		return ""
	}
	hash, err := a.db.AccountHash(r.Context(), who)
	if writeFailed(w, r, storeAccount, err, "Cannot check the password") {
		return ""
	}
	if status := a.compare(r.Context(), member, hash, r.PostForm.Get("current")); status != 0 {
		msg := failure[status]
		if status == http.StatusUnauthorized {
			msg = deniedOwn
		}
		form(msg, status)
		return ""
	}
	a.own.reset(who.ID)
	return hash
}

func (a appServer) newLogin(w http.ResponseWriter, r *http.Request) {
	who, ok := a.owned(w, r)
	if !ok {
		return
	}
	hash := a.present(w, r, who, func(msg string, status int) { a.ownForm(w, r, msg, status) })
	if hash == "" {
		return
	}
	err := a.db.SetOwnLogin(r.Context(), session(r), who, hash, r.PostForm.Get("login"), time.Now())
	if msg, status := loginFailure(err); status != 0 {
		a.ownForm(w, r, msg, status)
		return
	}
	if writeFailed(w, r, storeUsername, err, "Cannot change the username") {
		return
	}
	http.Redirect(w, r, accountPath+"?saved="+savedLogin, http.StatusSeeOther)
}

// loginFailure returns the message and the status for a login that no account can get, or 0 for every other error.
func loginFailure(err error) (string, int) {
	switch {
	case errors.Is(err, store.ErrLogin):
		return "Use 3 to 32 of the characters a-z, 0-9, '.', '_' and '-' for the username. Nothing changed.",
			http.StatusBadRequest
	case errors.Is(err, store.ErrLoginTaken):
		return "Another account has this username. Nothing changed.", http.StatusConflict
	}
	return "", 0
}

func (a appServer) newOwnPassword(w http.ResponseWriter, r *http.Request) {
	who, ok := a.owned(w, r)
	if !ok {
		return
	}
	pw, msg := newPassword(r.PostForm)
	if msg != "" {
		a.ownForm(w, r, msg, http.StatusBadRequest)
		return
	}
	checked := a.present(w, r, who, func(msg string, status int) { a.ownForm(w, r, msg, status) })
	if checked == "" {
		return
	}
	hash := a.hash(r.Context(), member, pw)
	if hash == "" {
		a.ownForm(w, r, overloaded, http.StatusServiceUnavailable)
		return
	}
	token, err := a.db.SetAccountPassword(r.Context(), session(r), who, checked, hash, time.Now())
	if writeFailed(w, r, storePassword, err, "Cannot change the password") {
		return
	}
	if a.startSession(w, r, token, 0) {
		http.Redirect(w, r, accountPath+"?saved="+savedPass, http.StatusSeeOther)
	}
}

func (a appServer) signOutEverywhere(w http.ResponseWriter, r *http.Request) {
	who, ok := a.owned(w, r)
	if !ok {
		return
	}
	err := a.db.SignOutEverywhere(r.Context(), session(r), who, time.Now())
	if writeFailed(w, r, storeEndSession, err, "Cannot end the sessions") {
		return
	}
	a.waiting.drop(binding(r))
	a.leave(w, r)
}

func (a appServer) codePage(w http.ResponseWriter, r *http.Request) {
	a.codeForm(w, r, "", http.StatusOK)
}

func (a appServer) codeForm(w http.ResponseWriter, r *http.Request, msg string, status int) {
	a.render(w, r, ui.View{Page: ui.PageCode, Error: msg}, status)
}

func (a appServer) useCode(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	if r.ParseForm() != nil {
		a.codeForm(w, r, "Invalid request", http.StatusBadRequest)
		return
	}
	pw, msg := newPassword(r.PostForm)
	if msg != "" {
		a.codeForm(w, r, msg, http.StatusBadRequest)
		return
	}
	who, token, status, err := a.redeem(r, pw)
	if status == http.StatusInternalServerError {
		fail(w, r, storeEnroll, "Cannot set the password", err)
		return
	}
	if status != 0 {
		msg = failure[status]
		if status == http.StatusUnauthorized {
			msg = deniedCode
		}
		a.codeForm(w, r, msg, status)
		return
	}
	logAccount(r, who)
	a.grant(w, r, token, 0)
}

// redeem uses a one-time code. It returns the same as admitAccount. A wrong code causes no work for a hash, and every
// login causes the same statement.
func (a appServer) redeem(r *http.Request, pw string) (store.Account, string, int, error) {
	var none store.Account
	login, ok := store.LoginFor(r.PostForm.Get("login"))
	if !ok {
		return none, "", http.StatusUnauthorized, nil
	}
	now, code := time.Now(), r.PostForm.Get("code")
	if !a.invites.reserve(login, now) {
		return none, "", http.StatusTooManyRequests, nil
	}
	who, err := a.db.AccountForCode(r.Context(), login, code, now)
	if err != nil {
		return none, "", refused(err), err
	}
	hash := a.hash(r.Context(), visitor, pw)
	if hash == "" {
		return none, "", http.StatusServiceUnavailable, nil
	}
	token, err := a.db.UseAccountCode(r.Context(), who, code, hash, time.Now())
	if err != nil {
		return none, "", refused(err), err
	}
	a.invites.reset(login)
	return who, token, 0, nil
}

// refused returns the status for an error of the store.
func refused(err error) int {
	if errors.Is(err, store.ErrDenied) {
		return http.StatusUnauthorized
	}
	return http.StatusInternalServerError
}
