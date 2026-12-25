package server

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	cookieName = "packtrace_vehicle"
	formLimit  = 4096
	badVIN     = "Enter a 17-character VIN without I, O or Q."
	busy       = "Too many failed attempts. Wait one minute and try again."
	overloaded = "The server is busy. Try again in a moment."
)

var failure = map[int]string{http.StatusTooManyRequests: busy, http.StatusServiceUnavailable: overloaded}

// intro shows the start page of a visitor or of an account.
func (a appServer) intro(w http.ResponseWriter, r *http.Request, msg string, status int) {
	if g := gateOf(r); g != nil && g.user.ID != "" {
		a.mine(w, r, g.user, msg, status)
		return
	}
	a.start(w, r, msg, status)
}

func (a appServer) grant(w http.ResponseWriter, r *http.Request, token string, lifetime int) {
	if a.startSession(w, r, token, lifetime) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

// startSession hands the session to the browser, with 0 as the lifetime of the cookie until the browser closes. It is
// the only way to a new session. So it ends the earlier session of the browser, whose token would stay valid without a
// cookie. It also removes a public upload that waited there. It reports false after it has answered a failure.
func (a appServer) startSession(w http.ResponseWriter, r *http.Request, token string, lifetime int) bool {
	a.uses(r, token)
	if err := a.revoke(r); err != nil {
		fail(w, r, storeEndSession, "Cannot end the earlier session", err)
		return false
	}
	a.unpark(w, r)
	a.setCookie(w, r, cookieName, token, lifetime)
	return true
}

func (a appServer) setCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: a.secure || r.TLS != nil, MaxAge: maxAge})
}

// revoke ends the session of the browser.
func (a appServer) revoke(r *http.Request) error {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	a.waiting.drop(binding(r))
	return a.db.SignOut(r.Context(), c.Value)
}

func (a appServer) close(w http.ResponseWriter, r *http.Request) {
	a.account(r) // adds the account to the access log
	if err := a.revoke(r); err != nil {
		fail(w, r, storeEndSession, "Cannot end session", err)
		return
	}
	a.leave(w, r)
}

// leave makes the browser forget its session, which has ended.
func (a appServer) leave(w http.ResponseWriter, r *http.Request) {
	a.unpark(w, r)
	a.setCookie(w, r, cookieName, "", -1)
	if _, err := r.Cookie(traceCookie); err == nil {
		a.newTrace(w, r)
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// bound checks the session, size and binding of a small form.
func (a appServer) bound(w http.ResponseWriter, r *http.Request) (store.Vehicle, bool) {
	return a.boundWithin(w, r, 1024)
}

func (a appServer) boundWithin(w http.ResponseWriter, r *http.Request, size int64) (store.Vehicle, bool) {
	v, status := a.subject(r)
	switch status {
	case http.StatusUnauthorized:
		http.Error(w, signInAgain, status)
		return v, false
	case http.StatusNotFound:
		a.absent(w, r)
		return v, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, size)
	if r.ParseForm() != nil {
		http.Error(w, "Invalid request", 400)
		return v, false
	}
	return v, sameSession(w, r)
}

// writeFailed answers a failed write and reports whether it did. The store refuses a write if the session ended after
// the first check of the request.
func writeFailed(w http.ResponseWriter, r *http.Request, op cause, err error, msg string) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrDenied):
		http.Error(w, signInAgain, http.StatusUnauthorized)
	default:
		fail(w, r, op, msg, err)
	}
	return true
}

func sameSession(w http.ResponseWriter, r *http.Request) bool {
	if r.PostForm.Get("binding") != binding(r) {
		http.Error(w, "Another session was opened in this browser. Refresh first.", http.StatusConflict)
		return false
	}
	return true
}

func binding(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte("upload:"+c.Value)))
}
