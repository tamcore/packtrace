package server

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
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
	annotate(r, slog.String("vehicle", v.Key[:12]))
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
	annotate(r, slog.String("vin", strings.ToUpper(strings.TrimSpace(r.PostForm.Get("vin")))))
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
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: a.secure || r.TLS != nil, MaxAge: int(store.TTL.Seconds())})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a appServer) revoke(r *http.Request) error {
	if c, err := r.Cookie(cookieName); err == nil {
		return a.db.Lock(r.Context(), c.Value)
	}
	return nil
}

func (a appServer) close(w http.ResponseWriter, r *http.Request) {
	if err := a.revoke(r); err != nil {
		http.Error(w, "Cannot end session", 500)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", HttpOnly: true, MaxAge: -1,
		SameSite: http.SameSiteStrictMode, Secure: a.secure || r.TLS != nil})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func binding(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte("upload:"+c.Value)))
}
