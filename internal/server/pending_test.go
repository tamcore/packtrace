package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

func TestSessionEndRemovesPendingUpload(t *testing.T) {
	for name, end := range map[string]func(c *http.Cookie) *http.Request{
		signedOut:      func(c *http.Cookie) *http.Request { return post("/sign-out", nil, c) },
		"everywhere":   func(c *http.Cookie) *http.Request { return ownReq(c, "/sign-out", url.Values{}) },
		"new password": func(c *http.Cookie) *http.Request { return passwordReq(c, password) },
		"other account": func(c *http.Cookie) *http.Request {
			r := signInReq(otherLogin, password)
			r.AddCookie(c)
			return r
		},
	} {
		s := accountSite(t)
		c := signIn(t, s.h, ownLogin)
		unplaced(t, s.h, c, fixture(t, startFile))
		check(t, s.h, end(c), http.StatusSeeOther)
		if n := len(s.a.waiting.items); n != 0 {
			t.Fatal(name, n)
		}
	}
}

func TestPendingUploadLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, end := newWaiting(), time.Now().Add(time.Hour)
		if !w.hold("a", pending{id: "1"}, end) {
			t.Fatal("rejected the first upload")
		}
		time.Sleep(reviewTime / 2)
		w.hold("a", pending{id: "2"}, end)
		if p, _ := w.get("a"); p.id != "2" || len(w.items) != 1 {
			t.Fatal("a session holds one upload")
		}
		time.Sleep(reviewTime/2 + time.Second)
		if _, ok := w.get("a"); !ok {
			t.Fatal("the timer of the replaced upload removed the new one")
		}
		time.Sleep(reviewTime / 2)
		synctest.Wait()
		if _, ok := w.get("a"); ok {
			t.Fatal("kept an upload too long")
		}
		w.hold("b", pending{}, time.Now().Add(time.Second))
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if _, ok := w.get("b"); ok || w.hold("b", pending{}, time.Now()) {
			t.Fatal("an upload outlived its session")
		}
	})
}

func TestExpiredUploadIsGoneBeforeItsCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, end := newWaiting(), time.Now().Add(time.Hour)
		w.hold("a", pending{id: "1"}, end)
		w.items["a"].timer.Stop() // the cleanup is late
		time.Sleep(reviewTime - time.Nanosecond)
		if _, ok := w.get("a"); !ok {
			t.Fatal("removed too early")
		}
		time.Sleep(time.Nanosecond)
		if _, ok := w.get("a"); ok || w.take("a", "1") || len(w.items) != 1 {
			t.Error("an expired upload was still available", ok, len(w.items))
		}
		if !w.hold("a", pending{id: "2"}, end) || !w.take("a", "2") {
			t.Error("no new upload after an expired one")
		}
	})
}

func TestPendingUploadLimits(t *testing.T) {
	w, end := newWaiting(), time.Now().Add(time.Hour)
	big := pending{parts: []part{{files: []string{strings.Repeat("x", waitingBytes/2)}}}}
	if !w.hold("a", big, end) || !w.hold("b", big, end) {
		t.Fatal("rejected uploads inside the limit")
	}
	if w.hold("c", pending{parts: []part{{files: []string{"x"}}}}, end) || !w.hold("a", big, end) {
		t.Fatal("size limit")
	}
	w = newWaiting()
	for i := range waitingCount {
		if !w.hold(strings.Repeat("k", i+1), pending{}, end) {
			t.Fatal(i)
		}
	}
	if w.hold("one more", pending{}, end) {
		t.Fatal("count limit")
	}
}

func TestFullWaitingRoomExplains(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, twoPacks())
	h := garageOf(t, db, a.routes())
	c := login(t, h, testVIN)
	for i := range waitingCount {
		a.waiting.hold(strings.Repeat("k", i+1), pending{}, time.Now().Add(time.Hour))
	}
	src := fixture(t, startFile)
	contains(t, check(t, h, upload(t, c, src), 503).Body.String(), "select the profile in the form")
	check(t, h, uploadAs(t, c, otherProfile, src), 303)
	if len(reports(t, db, testVIN)) != 1 {
		t.Fatal("a chosen profile needs no confirmation")
	}
}

func TestVisitorsCannotFillWaitingRoom(t *testing.T) {
	end := time.Now().Add(time.Hour)
	key := func(i int) string { return strings.Repeat("k", i+1) }
	w := newWaiting()
	for i := range anonymousCount {
		if !w.hold(key(i), pending{anonymous: true}, end) {
			t.Fatal(i)
		}
	}
	if w.hold("more", pending{anonymous: true}, end) || !w.hold("session", pending{}, end) {
		t.Fatal("visitors must leave places for accounts")
	}
	w = newWaiting()
	half := []part{{files: []string{strings.Repeat("x", anonymousBytes/2)}}}
	if !w.hold("a", pending{anonymous: true, parts: half}, end) ||
		!w.hold("b", pending{anonymous: true, parts: half}, end) ||
		w.hold("c", pending{anonymous: true, parts: []part{{files: []string{"x"}}}}, end) ||
		!w.hold("d", pending{parts: half}, end) {
		t.Fatal("size limit")
	}
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	h := garageOf(t, db, a.routes())
	for range anonymousCount {
		askedPublic(t, h, otherModel(t))
	}
	full := check(t, h, public(t, otherModel(t)), http.StatusServiceUnavailable).Body.String()
	contains(t, full, "Nothing was saved", `role="alert"`)
	published(t, h, native(t).BRC())
	asked(t, h, login(t, h, testVIN), otherModel(t))
	if n := len(a.waiting.items); n != anonymousCount+1 {
		t.Error(n, "uploads wait")
	}
}
