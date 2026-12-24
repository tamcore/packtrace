package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	maxFailures   = 5
	failureWindow = time.Minute
	// maxCounted bounds the keys of one throttle.
	maxCounted = 1000
	// argonSlots bounds concurrent Argon2id work to about 2 x 19 MiB, well inside the chart's memory limit.
	argonSlots = 2
	// maxWaiting bounds the requests that wait for a slot. Requests without a session use at most half of the places,
	// so that they cannot keep out the others.
	maxWaiting  = 16
	maxVisitors = maxWaiting / 2
)

// party says if a request has a session.
type party bool

const (
	visitor party = false
	member  party = true
)

var (
	hashPassword   = store.HashPassword
	verifyPassword = store.VerifyPassword
	argonQueued    = func() {}
)

// line counts requests up to a limit. Requests without a session have their own, lower limit.
type line struct {
	most, mostVisitors int
	mu                 sync.Mutex
	total, visitors    int
}

func passwordLine() *line { return &line{most: maxWaiting, mostVisitors: maxVisitors} }
func uploadLine() *line   { return &line{most: uploadSlots, mostVisitors: visitorUploads} }

func (l *line) join(who party) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.total >= l.most || who == visitor && l.visitors >= l.mostVisitors {
		return false
	}
	l.add(who, 1)
	return true
}

func (l *line) leave(who party) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.add(who, -1)
}

func (l *line) add(who party, n int) {
	l.total += n
	if who == visitor {
		l.visitors += n
	}
}

// argon2 runs f while it holds a global Argon2id slot. It reports false if the line is full or ctx ends first.
func (a appServer) argon2(ctx context.Context, who party, f func()) bool {
	select {
	case a.argon <- struct{}{}:
	default:
		if !a.line.join(who) {
			note(ctx, overloadPassword, "")
			return false
		}
		argonQueued()
		select {
		case a.argon <- struct{}{}:
			a.line.leave(who)
		case <-ctx.Done():
			a.line.leave(who)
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

// throttle counts the attempts of each key, for example of a vehicle.
// ponytail: in-memory limit fits the documented single replica; move to the database for several replicas.
type throttle struct {
	mu    sync.Mutex
	fails map[string]window
}

type window struct {
	count int
	until time.Time
}

func newThrottle() *throttle { return &throttle{fails: map[string]window{}} }

// reserve counts an attempt before verification. It reports false when the window has no attempts left. It also refuses
// a new key while maxCounted others are counted.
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
	if f.count >= maxFailures || !ok && len(t.fails) >= maxCounted {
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
func (a appServer) verify(ctx context.Context, who party, key, hash, password string) int {
	if !a.passwords.reserve(key, time.Now()) {
		return http.StatusTooManyRequests
	}
	status := a.compare(ctx, who, hash, password)
	if status == 0 {
		a.passwords.reset(key)
	}
	return status
}

// compare is verify without a limit for the attempts.
func (a appServer) compare(ctx context.Context, who party, hash, password string) int {
	ok := false
	if !a.argon2(ctx, who, func() { ok = verifyPassword(hash, password) }) {
		return http.StatusServiceUnavailable
	}
	if !ok {
		return http.StatusUnauthorized
	}
	return 0
}

// hash returns "" when the request gets no Argon2id slot.
func (a appServer) hash(ctx context.Context, who party, password string) string {
	h := ""
	a.argon2(ctx, who, func() { h = hashPassword(password) })
	return h
}

func newPassword(form url.Values) (string, string) {
	pw := form.Get("new")
	if pw != form.Get("repeat") {
		return "", "The new passwords do not match."
	}
	if !store.PasswordFits(pw) {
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
	now := time.Now()
	if !a.codes.reserve(v.Key, now) {
		a.intro(w, r, busy, http.StatusTooManyRequests)
		return
	}
	token, status, err := a.claim(r.Context(), v, r.PostForm.Get("code"), pw, now)
	if status == 0 {
		a.codes.reset(v.Key)
		a.waiting.dropVehicle(v.Key)
	}
	if status == http.StatusInternalServerError {
		fail(w, r, storeEnroll, "Cannot set password", err)
		return
	}
	if status != 0 {
		a.intro(w, r, failure[status], status)
		return
	}
	a.grant(w, r, token, vehicleLifetime)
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
	hash := a.hash(ctx, visitor, pw)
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
		http.Error(w, ended(r), http.StatusUnauthorized)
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
	if status := a.verify(r.Context(), member, v.Key, hash, r.PostForm.Get("current")); status != 0 {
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
		if next = a.hash(r.Context(), member, pw); next == "" {
			a.history(w, r, v, failure[http.StatusServiceUnavailable], http.StatusServiceUnavailable)
			return
		}
	}
	token, err := a.db.SetPassword(r.Context(), session(r), v, time.Now(), hash, next)
	if writeFailed(w, r, storePassword, err, "Cannot change password") {
		return
	}
	a.waiting.dropVehicle(v.Key)
	a.grant(w, r, token, vehicleLifetime)
}
