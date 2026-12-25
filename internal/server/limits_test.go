package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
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

func change(next string) url.Values {
	return url.Values{fieldCurrent: {password}, fieldNew: {next}, fieldRepeat: {next}}
}

func TestFullLineAnswersAtOnce(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	h := a.routes()
	owner := enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	browser, id := parked(t, h, native(t).BRC())
	code := setupCode(t, db, siblingVIN)
	for range argonSlots {
		a.argon <- struct{}{}
	}
	a.line.total, a.line.visitors = maxVisitors, maxVisitors
	busyAt := func(r *http.Request) {
		t.Helper()
		c := newClient(t, h)
		w, lines := c.send(r, http.StatusServiceUnavailable)
		contains(t, w.Body.String(), overloaded)
		if cause := failed(t, c, w, lines, "WARN"); cause != string(overloadPassword) {
			t.Errorf("%s: cause %q", r.URL.Path, cause)
		}
	}
	busyAt(openReq(testVIN, password))
	busyAt(claim(browser, id, secret(password)))
	busyAt(enrollReq(siblingVIN, code, password))
	enroll(t, h, siblingVIN, "AAAA-BBBB-CCCC-DDDD", password, 401)
	openWith(t, h, siblingVIN, "", 303)

	next := password + " 2"
	queued, done := make(chan struct{}, 1), make(chan int, 1)
	hook := argonQueued
	argonQueued = func() { queued <- struct{}{} }
	go func() { done <- serve(h, confirmForm(owner, "/password", change(next))) }()
	receive(t, queued, 1, "requests with a session in the line")
	argonQueued = hook
	a.line.total = maxWaiting + 1
	busyAt(confirmForm(owner, "/password", change(next)))
	a.line.total, a.line.visitors = 1, 0
	for range argonSlots {
		<-a.argon
	}
	if status := receive(t, done, 1, "password changes")[0]; status != http.StatusSeeOther || a.line.total != 0 {
		t.Fatal("the request that waited", status, a.line.total)
	}
	enroll(t, h, siblingVIN, code, password, 303)
	openWith(t, h, testVIN, next, 303)
}

func TestFullCounterAnswersAlike(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	h := a.routes()
	code := setupCode(t, db, testVIN)
	enroll(t, h, testVIN, "AAAA-BBBB-CCCC-DDDD", password, 401)
	for i := range maxCounted - 1 {
		a.codes.reserve(strconv.Itoa(i), time.Now())
	}
	known, unknown := check(t, h, enrollReq(siblingVIN, setupCode(t, db, siblingVIN), password), 429),
		check(t, h, enrollReq("TEST0000000020002", code, password), 429)
	contains(t, known.Body.String(), busy)
	if known.Body.String() != unknown.Body.String() {
		t.Error("the answer shows which VIN has a code")
	}
	enroll(t, h, testVIN, code, password, 303)
	openWith(t, h, testVIN, password, 303)
}

func TestForwardedAddressChangesNoLimit(t *testing.T) {
	h, db := app(t)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	for i := range maxFailures + 1 {
		r := openReq(testVIN, wrong)
		r.Header.Set("X-Forwarded-For", "192.0.2."+strconv.Itoa(i))
		r.Header.Set("X-Real-IP", "192.0.2."+strconv.Itoa(i))
		r.RemoteAddr = "198.51.100." + strconv.Itoa(i) + ":1"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if want := map[bool]int{true: 401, false: 429}[i < maxFailures]; w.Code != want {
			t.Errorf("attempt %d: %d want %d", i+1, w.Code, want)
		}
	}
}
