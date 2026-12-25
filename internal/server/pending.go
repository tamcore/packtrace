package server

import (
	"cmp"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	reviewTime   = 10 * time.Minute
	waitingCount = 16
	// waitingBytes keeps all pending uploads well inside the chart's memory limit.
	waitingBytes = 2 * limit
	// Anonymous uploads use at most half of the places and bytes, so that visitors cannot block owners.
	anonymousCount = waitingCount / 2
	anonymousBytes = waitingBytes / 2
)

// pending is an upload that needs a decision. It exists only in memory, never on disk or in a backup.
type pending struct {
	id, vehicle, name string
	parts             []part
	total             int            // recordings in the archive, 0 for every other upload
	extras            battery.Extras // what an archive contains besides them
	chosen            string         // the last answer to the profile question
	timer             *time.Timer
	end               time.Time     // the first question sets it, and all further ones share it
	taken             bool          // a request works on it
	from              string        // the ID that it had while it waited for its vehicle
	anonymous         bool          // nobody proved a right to the vehicle with a password or an account
	owner             store.Vehicle // the vehicle that a recording names, before anybody opened it
	nameless          bool          // a recording without a valid VIN
	confirmed         bool          // the user named the vehicle of a nameless recording
	landed            bool          // from the start page, which shows no open vehicle
	link              string        // of a public report, the same one in each attempt to save it
}

func (p pending) size() int {
	n := 0
	for _, t := range p.parts {
		for _, f := range t.files {
			n += len(f)
		}
	}
	return n
}

// minutes returns the time that is left for an answer, rounded up.
func (p pending) minutes() int { return max(1, int(math.Ceil(time.Until(p.end).Minutes()))) }

// expired is also true before the timer frees the memory.
func (p pending) expired() bool { return !time.Now().Before(p.end) }

// waiting holds at most one upload per session, under the session-bound form value.
// ponytail: in-memory state fits the documented single replica, like throttle.
type waiting struct {
	mu    sync.Mutex
	items map[string]pending
}

func newWaiting() *waiting { return &waiting{items: map[string]pending{}} }

// hold replaces the upload of a session. It reports false when the limits or the end of the session forbid it.
func (w *waiting) hold(key string, p pending, sessionEnd time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.remove(key)
	if p.end.IsZero() {
		p.end = time.Now().Add(reviewTime)
	}
	if p.end.After(sessionEnd) {
		p.end = sessionEnd
	}
	life := time.Until(p.end)
	if life <= 0 || !w.fits(p, waitingCount, waitingBytes, func(pending) bool { return true }) ||
		p.anonymous && !w.fits(p, anonymousCount, anonymousBytes, func(o pending) bool { return o.anonymous }) {
		return false
	}
	p.parts = slices.Clone(p.parts)
	for i := range p.parts {
		p.parts[i].attempt = cmp.Or(p.parts[i].attempt, store.NewAttempt())
	}
	id := p.id
	p.timer = time.AfterFunc(life, func() { w.end(key, id, false) })
	w.items[key] = p
	return true
}

// fits reports whether p stays within the limits together with the counted uploads. An upload that p replaces does not
// count twice.
func (w *waiting) fits(p pending, count, size int, counted func(pending) bool) bool {
	n, total := 0, p.size()
	for _, other := range w.items {
		if counted(other) && (!other.taken || other.id != p.from) {
			n, total = n+1, total+other.size()
		}
	}
	return n < count && total <= size
}

func (w *waiting) get(key string) (pending, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, ok := w.items[key]
	return p, ok && !p.taken && !p.expired()
}

// take gives the upload to one request, so that only this one can save it. It keeps its place until end, so that a new
// password, the end of the session or the time limit can still remove it.
func (w *waiting) take(key, id string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, ok := w.items[key]
	if !ok || p.taken || p.id != id || p.expired() {
		return false
	}
	p.taken = true
	w.items[key] = p
	return true
}

// end removes the upload, or lets it wait again for its remaining time.
func (w *waiting) end(key, id string, again bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, ok := w.items[key]
	switch {
	case !ok || p.id != id:
	case again:
		p.taken = false
		w.items[key] = p
	default:
		w.remove(key)
	}
}

// conclude ends the work of a request on an upload. After a failure of the server, the user can repeat the step.
func (a appServer) conclude(r *http.Request, key, id string) {
	a.waiting.end(key, id, traceOf(r.Context()).failed)
}

// drop ends the wait of one session.
func (w *waiting) drop(key string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.remove(key)
}

// dropVehicle ends the wait of every session of a vehicle.
func (w *waiting) dropVehicle(vehicle string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for k, p := range w.items {
		if p.vehicle == vehicle {
			w.remove(k)
		}
	}
}

func (w *waiting) remove(key string) {
	if p, ok := w.items[key]; ok {
		p.timer.Stop()
		delete(w.items, key)
	}
}
