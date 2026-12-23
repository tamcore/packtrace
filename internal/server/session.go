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
	if err != nil {
		return store.Vehicle{}, false
	}
	v, err := a.db.Lookup(r.Context(), c.Value, time.Now())
	if err != nil {
		return store.Vehicle{}, false
	}
	a.uses(r, c.Value)
	if v.VIN != "" {
		annotate(r, slog.String("vin", v.VIN))
	}
	return v, true
}

func (a appServer) intro(w http.ResponseWriter, msg string, status int) {
	ui.Render(w, a.page, ui.View{Error: msg}, status)
}

func (a appServer) open(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	if r.ParseForm() != nil {
		a.intro(w, "Invalid request", 400)
		return
	}
	v, ok := store.VehicleFor(r.PostForm.Get("vin"))
	if !ok {
		a.intro(w, badVIN, 400)
		return
	}
	annotate(r, slog.String("vin", v.VIN))
	hash, err := a.db.Credential(r.Context(), v)
	if err != nil {
		http.Error(w, "Cannot open vehicle", 500)
		return
	}
	if hash != "" {
		if status := a.verify(r.Context(), v.Key, hash, r.PostForm.Get("password")); status != 0 {
			a.intro(w, failure[status], status)
			return
		}
	}
	if err = a.revoke(r); err != nil {
		http.Error(w, "Cannot switch vehicles", 500)
		return
	}
	token, err := a.db.Unlock(r.Context(), v, hash, time.Now())
	if errors.Is(err, store.ErrDenied) {
		a.intro(w, denied, http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "Cannot open vehicle", 500)
		return
	}
	a.grant(w, r, token)
}

func (a appServer) grant(w http.ResponseWriter, r *http.Request, token string) {
	a.startSession(w, r, token)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// startSession hands the session to the browser and removes an upload that waited there for a vehicle.
func (a appServer) startSession(w http.ResponseWriter, r *http.Request, token string) {
	a.uses(r, token)
	a.unpark(w, r)
	a.setCookie(w, r, cookieName, token, int(store.TTL.Seconds()))
}

func (a appServer) setCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: a.secure || r.TLS != nil, MaxAge: maxAge})
}

func (a appServer) revoke(r *http.Request) error {
	if c, err := r.Cookie(cookieName); err == nil {
		a.waiting.drop(binding(r))
		return a.db.Lock(r.Context(), c.Value)
	}
	return nil
}

func (a appServer) close(w http.ResponseWriter, r *http.Request) {
	a.vehicle(r) // adds the VIN to the access log
	if err := a.revoke(r); err != nil {
		http.Error(w, "Cannot end session", 500)
		return
	}
	a.unpark(w, r)
	a.setCookie(w, r, cookieName, "", -1)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// bound checks the session, size and binding of a small form.
func (a appServer) bound(w http.ResponseWriter, r *http.Request) (store.Vehicle, bool) {
	return a.boundWithin(w, r, 1024)
}

func (a appServer) boundWithin(w http.ResponseWriter, r *http.Request, size int64) (store.Vehicle, bool) {
	v, ok := a.vehicle(r)
	if !ok {
		http.Error(w, "Open the vehicle again", http.StatusUnauthorized)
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
func writeFailed(w http.ResponseWriter, err error, msg string) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrDenied):
		http.Error(w, "Open the vehicle again", http.StatusUnauthorized)
	default:
		http.Error(w, msg, 500)
	}
	return true
}

func sameSession(w http.ResponseWriter, r *http.Request) bool {
	if r.PostForm.Get("binding") != binding(r) {
		http.Error(w, "Vehicle changed. Refresh first.", http.StatusConflict)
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
