package server

import (
	"crypto/sha256"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const cookieName = "packtrace_vehicle"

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

func (a appServer) open(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if r.ParseForm() != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	v, ok := store.VehicleFor(r.PostForm.Get("vin"))
	if !ok {
		http.Error(w, "Enter a 17-character VIN without I, O or Q.", 400)
		return
	}
	annotate(r, slog.String("vin", strings.ToUpper(strings.TrimSpace(r.PostForm.Get("vin")))))
	if err := a.revoke(r); err != nil {
		http.Error(w, "Cannot switch vehicles", 500)
		return
	}
	token, err := a.db.Unlock(r.Context(), v, time.Now())
	if err != nil {
		http.Error(w, "Cannot open vehicle", 500)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil, MaxAge: int(store.TTL.Seconds())})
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
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", HttpOnly: true, MaxAge: -1})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func binding(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte("upload:"+c.Value)))
}
