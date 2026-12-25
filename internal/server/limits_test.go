package server

import (
	"context"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// Changing the key each time must not fill the memory. Keys that are already counted keep their attempts.
func TestCounterHoldsLimitedKeys(t *testing.T) {
	c, start := newThrottle(), time.Now()
	for i := range maxCounted {
		if !c.reserve(strconv.Itoa(i), start) {
			t.Fatal("refused key", i)
		}
	}
	if c.reserve("new", start.Add(failureWindow)) {
		t.Error("counts more keys than allowed")
	}
	for n := 1; n < maxFailures; n++ {
		if !c.reserve("0", start) {
			t.Error("a counted key lost attempt", n)
		}
	}
	if c.reserve("0", start) {
		t.Error("a counted key has too many attempts")
	}
	if c.reset("1"); !c.reserve("new", start) || c.reserve("newer", start) || len(c.fails) != maxCounted {
		t.Error("a success must free exactly one place", len(c.fails))
	}
	if !c.reserve("later", start.Add(failureWindow+1)) || len(c.fails) != 1 {
		t.Error("places stay taken after the end of the window", len(c.fails))
	}
}

func TestArgonLineIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := appServer{argon: make(chan struct{}, argonSlots), line: passwordLine()}
		var ran, refused atomic.Int32
		open := make(chan struct{})
		ctx, cancel := context.WithCancel(t.Context())
		// arrive starts n requests that stay until open is closed. It returns how many got their answer at once.
		arrive := func(n int, who party) int {
			before := refused.Load()
			for range n {
				go func() {
					if a.argon2(ctx, who, func() { <-open }) {
						ran.Add(1)
					} else {
						refused.Add(1)
					}
				}()
			}
			synctest.Wait()
			return int(refused.Load() - before)
		}
		if n := arrive(argonSlots+maxVisitors+3, visitor); n != 3 {
			t.Errorf("refused %d visitors, want 3", n)
		}
		if n := arrive(maxWaiting-maxVisitors+2, member); n != 2 {
			t.Errorf("refused %d requests with a session, want 2", n)
		}
		cancel()
		synctest.Wait()
		if a.line.total != 0 || a.line.visitors != 0 || len(a.argon) != argonSlots {
			t.Errorf("after the end of the requests: %d wait, %d visitors, %d slots", a.line.total, a.line.visitors,
				len(a.argon))
		}
		ctx = t.Context()
		if n := arrive(maxWaiting+1, member); n != 1 {
			t.Errorf("refused %d requests with a session, want 1", n)
		}
		if n := arrive(1, visitor); n != 1 {
			t.Error("a visitor got a place in a full line")
		}
		close(open)
		synctest.Wait()
		if a.line.total != 0 || len(a.argon) != 0 || ran.Load() != argonSlots+maxWaiting {
			t.Errorf("at the end: %d wait, %d slots, %d ran", a.line.total, len(a.argon), ran.Load())
		}
	})
}

func TestArgonSlotIsFreeAfterPanic(t *testing.T) {
	a := appServer{argon: make(chan struct{}, argonSlots), line: passwordLine()}
	func() {
		defer func() { _ = recover() }()
		a.argon2(t.Context(), visitor, func() { panic("synthetic") })
	}()
	if len(a.argon) != 0 {
		t.Error("the slot stays taken")
	}
}

func TestFullLineAnswersAtOnce(t *testing.T) {
	s := accountSite(t)
	owner, code := signIn(t, s.h, ownLogin), s.code(t, idC)
	a := s.a
	for range argonSlots {
		a.argon <- struct{}{}
	}
	a.line.total, a.line.visitors = maxVisitors, maxVisitors
	busyAt := func(r *http.Request) {
		t.Helper()
		c := newClient(t, s.h)
		w, lines := c.send(r, http.StatusServiceUnavailable)
		contains(t, w.Body.String(), overloaded)
		if cause := failed(t, c, w, lines, "WARN"); cause != string(overloadPassword) {
			t.Errorf("%s: cause %q", r.URL.Path, cause)
		}
	}
	busyAt(signInReq(ownLogin, password))
	busyAt(codeReq(noPassword, code, nextPassword))
	check(t, s.h, codeReq(noPassword, "AAAA-BBBB-CCCC-DDDD", nextPassword), http.StatusUnauthorized)

	queued, done := make(chan struct{}, 1), make(chan int, 1)
	hook := argonQueued
	argonQueued = func() { queued <- struct{}{} }
	go func() { done <- serve(s.h, usernameReq(owner, password, newName)) }()
	receive(t, queued, 1, "requests with a session in the line")
	argonQueued = hook
	a.line.total = maxWaiting + 1
	busyAt(usernameReq(owner, password, newName))
	a.line.total, a.line.visitors = 1, 0
	for range argonSlots {
		<-a.argon
	}
	if status := receive(t, done, 1, "changes")[0]; status != http.StatusSeeOther || a.line.total != 0 {
		t.Fatal("the request that waited", status, a.line.total)
	}
	check(t, s.h, codeReq(noPassword, code, nextPassword), http.StatusSeeOther)
}
