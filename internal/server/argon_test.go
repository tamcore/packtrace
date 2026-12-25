package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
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

// Passwords and codes share the slots, also those of different logins.
func TestArgonBoundIsSharedAcrossLogins(t *testing.T) {
	s := accountSite(t)
	reqs := []*http.Request{codeReq(ownLogin, s.code(t, idA), nextPassword),
		codeReq(noPassword, s.code(t, idC), nextPassword), signInReq(ownLogin, wrong), signInReq(otherLogin, wrong),
		signInReq(noPassword, wrong), signInReq(stranger, wrong)}
	g := blockArgon(t)
	var wg sync.WaitGroup
	for _, r := range reqs {
		wg.Go(func() { serve(s.h, r) })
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
	if n := g.calls.Load(); int(n) != len(reqs) || len(s.a.argon) != 0 {
		t.Fatalf("%d calls, want %d, and %d slots stay taken", n, len(reqs), len(s.a.argon))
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
