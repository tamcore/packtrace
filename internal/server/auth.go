package server

import (
	"context"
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

// throttle counts the attempts of each key, for example of a login.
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

// compare returns 0 on success, otherwise the HTTP status of the generic failure.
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
