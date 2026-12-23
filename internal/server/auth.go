package server

import (
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	maxFailures   = 5
	failureWindow = time.Minute
	minPassword   = 12
	maxPassword   = 128
)

var hashPassword = store.HashPassword

// ponytail: in-memory per-vehicle limit fits the documented single replica; move to SQLite for several replicas.
type throttle struct {
	mu    sync.Mutex
	fails map[string]window
}

type window struct {
	count int
	until time.Time
}

func (t *throttle) allow(key string, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	f := t.fails[key]
	return now.After(f.until) || f.count < maxFailures
}

func (t *throttle) fail(key string, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, f := range t.fails {
		if now.After(f.until) {
			delete(t.fails, k)
		}
	}
	f, ok := t.fails[key]
	if !ok {
		f = window{until: now.Add(failureWindow)}
	}
	t.fails[key] = window{f.count + 1, f.until}
}

func (t *throttle) reset(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.fails, key)
}

// verify returns 0 on success, otherwise the HTTP status of the generic failure.
func (a appServer) verify(key, hash, password string) int {
	now := time.Now()
	if !a.limit.allow(key, now) {
		return http.StatusTooManyRequests
	}
	if !store.VerifyPassword(hash, password) {
		a.limit.fail(key, now)
		return http.StatusUnauthorized
	}
	a.limit.reset(key)
	return 0
}

func newPassword(form url.Values) (string, string) {
	pw := form.Get("new")
	if pw != form.Get("repeat") {
		return "", "The new passwords do not match."
	}
	if n := utf8.RuneCountInString(pw); n < minPassword || n > maxPassword {
		return "", "Use 12 to 128 characters for the new password."
	}
	return pw, ""
}

func (a appServer) enroll(w http.ResponseWriter, r *http.Request) {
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
	pw, msg := newPassword(r.PostForm)
	if msg != "" {
		a.intro(w, msg, 400)
		return
	}
	key, now := "enroll:"+v.Key, time.Now()
	if !a.limit.allow(key, now) {
		a.intro(w, busy, http.StatusTooManyRequests)
		return
	}
	code := r.PostForm.Get("code")
	valid, err := a.db.SetupCodeValid(r.Context(), v, code, now)
	if err != nil {
		http.Error(w, "Cannot set password", 500)
		return
	}
	token := ""
	if !valid {
		err = store.ErrDenied
	} else {
		token, err = a.db.Enroll(r.Context(), v, code, hashPassword(pw), now)
	}
	if errors.Is(err, store.ErrDenied) {
		a.limit.fail(key, now)
		a.intro(w, denied, http.StatusUnauthorized)
		return
	}
	if err == nil {
		a.limit.reset(key)
		err = a.revoke(r)
	}
	if err != nil {
		http.Error(w, "Cannot set password", 500)
		return
	}
	a.grant(w, r, token)
}

func (a appServer) password(w http.ResponseWriter, r *http.Request) {
	v, ok := a.vehicle(r)
	if !ok {
		http.Error(w, "Open the vehicle again", http.StatusUnauthorized)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	if r.ParseForm() != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	hash, err := a.db.Credential(r.Context(), v)
	if err != nil {
		http.Error(w, "Cannot change password", 500)
		return
	}
	if hash == "" {
		a.history(w, r, v, "This vehicle has no password.", http.StatusConflict)
		return
	}
	if status := a.verify(v.Key, hash, r.PostForm.Get("current")); status != 0 {
		a.history(w, r, v, failure[status], status)
		return
	}
	next := ""
	if r.PostForm.Get("action") != "remove" {
		pw, msg := newPassword(r.PostForm)
		if msg != "" {
			a.history(w, r, v, msg, 400)
			return
		}
		next = store.HashPassword(pw)
	}
	token, err := a.db.SetPassword(r.Context(), v, hash, next, time.Now())
	if errors.Is(err, store.ErrDenied) {
		a.history(w, r, v, "The password changed in another session. Try again.", http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, "Cannot change password", 500)
		return
	}
	a.grant(w, r, token)
}
