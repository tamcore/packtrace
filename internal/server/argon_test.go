package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const stuck = 10 * time.Second

// gate blocks every Argon2id call until opened and records the peak number of calls in flight.
type gate struct {
	open     chan struct{}
	entered  chan struct{}
	queued   chan struct{}
	calls    atomic.Int32
	inFlight atomic.Int32
	peak     atomic.Int32
}

func blockArgon(t *testing.T) *gate {
	t.Helper()
	g := &gate{open: make(chan struct{}), entered: make(chan struct{}, 64), queued: make(chan struct{}, 64)}
	origHash, origVerify, origQueued := hashPassword, verifyPassword, argonQueued
	hashPassword = func(string) string { g.wait(); return "$argon2id$fake" }
	verifyPassword = func(string, string) bool { g.wait(); return false }
	argonQueued = func() { g.queued <- struct{}{} }
	t.Cleanup(func() { hashPassword, verifyPassword, argonQueued = origHash, origVerify, origQueued })
	return g
}

func (g *gate) wait() {
	g.calls.Add(1)
	n := g.inFlight.Add(1)
	for p := g.peak.Load(); n > p && !g.peak.CompareAndSwap(p, n); p = g.peak.Load() {
	}
	g.entered <- struct{}{}
	<-g.open
	g.inFlight.Add(-1)
}

func receive[T any](t *testing.T, ch <-chan T, n int, what string) []T {
	t.Helper()
	got := make([]T, 0, n)
	for range n {
		select {
		case v := <-ch:
			got = append(got, v)
		case <-time.After(stuck):
			t.Fatalf("waited for %d %s, got %d", n, what, len(got))
		}
	}
	return got
}

func serve(h http.Handler, r *http.Request) int {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code
}

func enrollForm(t *testing.T, db *store.Store, vin string) *http.Request {
	t.Helper()
	return enrollReq(vin, setupCode(t, db, vin), password)
}

func TestConcurrentWrongPasswordsReserveAttempts(t *testing.T) {
	h, db := app(t)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	g := blockArgon(t)
	const requests = 4 * maxFailures
	results := make(chan int, requests)
	var wg sync.WaitGroup
	for range requests {
		wg.Go(func() {
			results <- serve(h, openReq(testVIN, wrong))
		})
	}
	for _, code := range receive(t, results, requests-maxFailures, "throttled responses") {
		if code != http.StatusTooManyRequests {
			t.Fatalf("status %d before any verification finished", code)
		}
	}
	close(g.open)
	wg.Wait()
	close(results)
	for code := range results {
		if code != http.StatusUnauthorized {
			t.Fatalf("verified attempt returned %d", code)
		}
	}
	if n := g.calls.Load(); n != maxFailures {
		t.Fatalf("%d verifications, want %d", n, maxFailures)
	}
}

func TestArgonBoundSharedAcrossVehicles(t *testing.T) {
	h, db := app(t)
	reqs := make([]*http.Request, 0, 6)
	for i := range 3 {
		vin := fmt.Sprintf("TEST00000000%d0001", i+1)
		enroll(t, h, vin, setupCode(t, db, vin), password, 303)
		reqs = append(reqs, openReq(vin, wrong),
			enrollForm(t, db, fmt.Sprintf("TEST00000000%d0001", i+5)))
	}
	g := blockArgon(t)
	var wg sync.WaitGroup
	for _, r := range reqs {
		wg.Go(func() { serve(h, r) })
	}
	receive(t, g.entered, argonSlots, "Argon2id calls")
	receive(t, g.queued, len(reqs)-argonSlots, "queued requests")
	if n := g.inFlight.Load(); n != argonSlots {
		t.Fatalf("%d calls in flight, want %d", n, argonSlots)
	}
	close(g.open)
	wg.Wait()
	if p := g.peak.Load(); p > argonSlots {
		t.Fatalf("peak %d Argon2id calls, bound is %d", p, argonSlots)
	}
	if n := g.calls.Load(); int(n) != len(reqs) {
		t.Fatalf("%d calls, want %d", n, len(reqs))
	}
}

func TestArgonSlotsReleasedAfterErrors(t *testing.T) {
	h, db := app(t)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	g := blockArgon(t)
	var wg sync.WaitGroup
	for i := range argonSlots {
		r := enrollForm(t, db, fmt.Sprintf("TEST00000000%d0002", i))
		wg.Go(func() { serve(h, r) })
	}
	receive(t, g.entered, argonSlots, "Argon2id calls")
	close(g.open)
	wg.Wait()
	for range maxFailures - 1 {
		openWith(t, h, testVIN, wrong, 401)
	}
	if n := g.calls.Load(); n != argonSlots+maxFailures-1 {
		t.Fatalf("%d calls, want %d", n, argonSlots+maxFailures-1)
	}
}

func TestArgonWaitEndsWithRequest(t *testing.T) {
	a := appServer{argon: make(chan struct{}, argonSlots), line: passwordLine()}
	for range argonSlots {
		a.argon <- struct{}{}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if a.argon2(ctx, visitor, func() { t.Fatal("ran without a slot") }) {
		t.Fatal("acquired a slot from a full pool")
	}
	<-a.argon
	ran := false
	if !a.argon2(t.Context(), visitor, func() { ran = true }) || !ran || len(a.argon) != argonSlots-1 {
		t.Fatal("slot not acquired or not released", ran, len(a.argon))
	}
}
