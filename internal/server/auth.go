package server

import (
	"context"
	"errors"
	"log/slog"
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
	// argonSlots bounds concurrent Argon2id work to about 2 x 19 MiB, well inside the chart's memory limit.
	argonSlots = 2
)

var (
	hashPassword   = store.HashPassword
	verifyPassword = store.VerifyPassword
	argonQueued    = func() {}
)

// argon2 runs f while it holds one of the global Argon2id slots. It reports false when ctx ends first.
func (a appServer) argon2(ctx context.Context, f func()) bool {
	select {
	case a.argon <- struct{}{}:
	default:
		argonQueued()
		select {
		case a.argon <- struct{}{}:
		case <-ctx.Done():
			if clientLeft(ctx, ctx.Err()) {
				traceOf(ctx).canceled = true
			} else {
				note(ctx, timeoutPassword, "")
			}
			return false
		}
	}
	defer func() { <-a.argon }()
	f()
	return true
}

// ponytail: in-memory per-vehicle limit fits the documented single replica; move to SQLite for several replicas.
type throttle struct {
	mu    sync.Mutex
	fails map[string]window
}

type window struct {
	count int
	until time.Time
}

// reserve counts an attempt before verification and reports false when the window has no attempts left.
func (t *throttle) reserve(key string, now time.Time) bool {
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
	if f.count >= maxFailures {
		return false
	}
	t.fails[key] = window{f.count + 1, f.until}
	return true
}

func (t *throttle) reset(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.fails, key)
}

// verify returns 0 on success, otherwise the HTTP status of the generic failure.
func (a appServer) verify(ctx context.Context, key, hash, password string) int {
	if !a.limit.reserve(key, time.Now()) {
		return http.StatusTooManyRequests
	}
	ok := false
	if !a.argon2(ctx, func() { ok = verifyPassword(hash, password) }) {
		return http.StatusServiceUnavailable
	}
	if !ok {
		return http.StatusUnauthorized
	}
	a.limit.reset(key)
	return 0
}

// hash returns "" when ctx ends before an Argon2id slot is free.
func (a appServer) hash(ctx context.Context, password string) string {
	h := ""
	a.argon2(ctx, func() { h = hashPassword(password) })
	return h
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
		a.intro(w, r, "Invalid request", 400)
		return
	}
	v, ok := store.VehicleFor(r.PostForm.Get("vin"))
	if !ok {
		a.intro(w, r, badVIN, 400)
		return
	}
	annotate(r, slog.String("vin", v.VIN))
	pw, msg := newPassword(r.PostForm)
	if msg != "" {
		a.intro(w, r, msg, 400)
		return
	}
	key, now := "enroll:"+v.Key, time.Now()
	if !a.limit.reserve(key, now) {
		a.intro(w, r, busy, http.StatusTooManyRequests)
		return
	}
	token, status, err := a.claim(r.Context(), v, r.PostForm.Get("code"), pw, now)
	if status == 0 {
		a.limit.reset(key)
		a.waiting.dropVehicle(v.Key)
		if err = a.revoke(r); err != nil {
			fail(w, r, storeEndSession, "Cannot set password", err)
			return
		}
	}
	if status == http.StatusInternalServerError {
		fail(w, r, storeEnroll, "Cannot set password", err)
		return
	}
	if status != 0 {
		a.intro(w, r, failure[status], status)
		return
	}
	a.grant(w, r, token)
}

// claim consumes code and stores pw. It returns 0 or the HTTP status of the failure, with the error of a status 500.
func (a appServer) claim(ctx context.Context, v store.Vehicle, code, pw string, now time.Time) (string, int,
	error) {
	valid, err := a.db.SetupCodeValid(ctx, v, code, now)
	if err != nil {
		return "", http.StatusInternalServerError, err
	}
	if !valid {
		return "", http.StatusUnauthorized, nil
	}
	hash := a.hash(ctx, pw)
	if hash == "" {
		return "", http.StatusServiceUnavailable, nil
	}
	token, err := a.db.Enroll(ctx, v, code, hash, now)
	if errors.Is(err, store.ErrDenied) {
		return "", http.StatusUnauthorized, nil
	}
	if err != nil {
		return "", http.StatusInternalServerError, err
	}
	return token, 0, nil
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
		fail(w, r, storeCredential, "Cannot change password", err)
		return
	}
	if hash == "" {
		a.history(w, r, v, "This vehicle has no password.", http.StatusConflict)
		return
	}
	if status := a.verify(r.Context(), v.Key, hash, r.PostForm.Get("current")); status != 0 {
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
		if next = a.hash(r.Context(), pw); next == "" {
			a.history(w, r, v, failure[http.StatusServiceUnavailable], http.StatusServiceUnavailable)
			return
		}
	}
	token, err := a.db.SetPassword(r.Context(), session(r), v, time.Now(), hash, next)
	if writeFailed(w, r, storePassword, err, "Cannot change password") {
		return
	}
	a.waiting.dropVehicle(v.Key)
	a.grant(w, r, token)
}
