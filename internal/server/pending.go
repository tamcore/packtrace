package server

import (
	"sync"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

const (
	reviewTime   = 10 * time.Minute
	waitingCount = 16
	// waitingBytes keeps all pending uploads well inside the chart's memory limit.
	waitingBytes = 2 * limit
)

// pending is an upload that needs a decision. It exists only in memory, never on disk or in a backup.
type pending struct {
	id, vehicle, name string
	files             []string
	match             battery.Match
	timer             *time.Timer
}

func (p pending) size() int {
	n := 0
	for _, f := range p.files {
		n += len(f)
	}
	return n
}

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
	total := p.size()
	for _, other := range w.items {
		total += other.size()
	}
	life := min(reviewTime, time.Until(sessionEnd))
	if life <= 0 || len(w.items) >= waitingCount || total > waitingBytes {
		return false
	}
	id := p.id
	p.timer = time.AfterFunc(life, func() { w.take(key, id) })
	w.items[key] = p
	return true
}

func (w *waiting) get(key string) (pending, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, ok := w.items[key]
	return p, ok
}

// take removes the upload, so that only one request can save it.
func (w *waiting) take(key, id string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p, ok := w.items[key]; !ok || p.id != id {
		return false
	}
	w.remove(key)
	return true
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
