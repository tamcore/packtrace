package server

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

const (
	cookieName = "packtrace_vehicle"
	formLimit  = 4096
	badVIN     = "Enter a 17-character VIN without I, O or Q."
	denied     = "Access denied. Check the VIN and the password or setup code."
	busy       = "Too many failed attempts. Wait one minute and try again."
	overloaded = "The server is busy. Try again in a moment."
)

var failure = map[int]string{http.StatusUnauthorized: denied, http.StatusTooManyRequests: busy,
	http.StatusServiceUnavailable: overloaded}

func (a appServer) vehicle(r *http.Request) (store.Vehicle, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil || a.onlyAccounts {
		return store.Vehicle{}, false
	}
	v, err := a.db.Lookup(r.Context(), c.Value, time.Now())
	if err != nil {
		lose(r, err)
		return store.Vehicle{}, false
	}
	a.uses(r, c.Value)
	if v.VIN != "" {
		annotate(r, slog.String("vin", v.VIN))
	}
	return v, true
}

// intro shows the start page of a visitor or of an account.
func (a appServer) intro(w http.ResponseWriter, r *http.Request, msg string, status int) {
	if g := gateOf(r); g != nil && g.user.ID != "" {
		a.mine(w, r, g.user, msg, status)
		return
	}
	if a.onlyAccounts {
		a.render(w, r, ui.View{Page: ui.PageStart, Error: msg}, status)
		return
	}
	a.render(w, r, ui.View{Error: msg}, status)
}

func (a appServer) open(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	if r.ParseForm() != nil {
		a.intro(w, r, "Invalid request", 400)
		return
	}
	v, ok := store.VehicleFor(r.PostForm.Get("vin"))
	if !ok {
		a.intro(w, r, badVIN, 400)
		return
	}
	annotate(r, slog.String("vin", v.VIN))
	hash, err := a.db.Credential(r.Context(), v)
	if err != nil {
		fail(w, r, storeCredential, "Cannot open vehicle", err)
		return
	}
	if hash != "" {
		if status := a.verify(r.Context(), visitor, v.Key, hash, r.PostForm.Get("password")); status != 0 {
			a.intro(w, r, failure[status], status)
			return
		}
	}
	token, err := a.db.Unlock(r.Context(), v, hash, time.Now())
	if errors.Is(err, store.ErrDenied) {
		a.intro(w, r, denied, http.StatusUnauthorized)
		return
	}
	if err != nil {
		fail(w, r, storeUnlock, "Cannot open vehicle", err)
		return
	}
	a.grant(w, r, token, vehicleLifetime)
}

func (a appServer) grant(w http.ResponseWriter, r *http.Request, token string, lifetime int) {
	if a.startSession(w, r, token, lifetime) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

// vehicleLifetime is the lifetime of the cookie in seconds.
const vehicleLifetime = int(store.TTL / time.Second)

// startSession hands the session to the browser, with 0 as the lifetime of the cookie until the browser closes. It is
// the only way to a new session. So it ends the earlier session of the browser, of either kind, whose token would stay
// valid without a cookie. It also removes an upload that waited there for a vehicle. It reports false after it has
// answered a failure.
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

// revoke ends the session of the browser, of either kind.
func (a appServer) revoke(r *http.Request) error {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	a.waiting.drop(binding(r))
	if err = a.db.Lock(r.Context(), c.Value); err != nil || !a.accounts {
		return err
	}
	return a.db.SignOut(r.Context(), c.Value)
}

func (a appServer) close(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.account(r); !ok { // adds the account or the VIN to the access log
		a.vehicle(r)
	}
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
		http.Error(w, ended(r), status)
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
		http.Error(w, ended(r), http.StatusUnauthorized)
	default:
		fail(w, r, op, msg, err)
	}
	return true
}

func sameSession(w http.ResponseWriter, r *http.Request) bool {
	if r.PostForm.Get("binding") != binding(r) {
		msg := "Vehicle changed. Refresh first."
		if g := gateOf(r); g != nil && g.user.ID != "" {
			msg = "Another session was opened in this browser. Refresh first."
		}
		http.Error(w, msg, http.StatusConflict)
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
