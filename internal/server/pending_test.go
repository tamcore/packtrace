package server

import (
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

func TestSessionEndRemovesPendingUpload(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, twoPacks())
	h := a.routes()
	src := fixture(t, startFile)
	gone := func(why string) {
		t.Helper()
		if n := len(a.waiting.items); n != 0 {
			t.Fatal(why, n)
		}
	}
	c := login(t, h, testVIN)
	asked(t, h, c, src)
	check(t, h, post("/close", nil, c), 303)
	gone("closed vehicle")
	c = login(t, h, testVIN)
	asked(t, h, c, src)
	check(t, h, post("/open", url.Values{fieldVIN: {siblingVIN}}, c), 303)
	gone("switched vehicle")
	c = login(t, h, testVIN)
	asked(t, h, c, src)
	owner := enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	gone("new password")
	asked(t, h, openWith(t, h, testVIN, password, 303), src)
	check(t, h, confirmForm(owner, "/password", change(password+"2")), 303)
	gone("password change from another session")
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
	h := a.routes()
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
		t.Fatal("visitors must leave places for open vehicles")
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
	for i := range anonymousCount {
		a.waiting.hold(key(i), pending{anonymous: true}, end)
	}
	full := check(t, a.routes(), dropped(t, nativeFor(t, "").BRC()), 503).Body.String()
	contains(t, full, "Nothing was saved")
	saved(t, a.routes(), dropped(t, native(t).BRC()))
}

// Everybody can open a vehicle without a password, so these sessions share the places of the visitors.
func TestOpenVehiclesLeavePlacesForOwners(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, twoPacks())
	a.accounts = true
	h, src := a.routes(), fixture(t, startFile)
	owner := enroll(t, h, siblingVIN, setupCode(t, db, siblingVIN), password, 303)
	user := newcomer(t, db, loginA)
	car := user.add(t, db, testVIN)
	for range anonymousCount {
		asked(t, h, login(t, h, testVIN), src)
	}
	stranger := login(t, h, testVIN)
	contains(t, check(t, h, upload(t, stranger, src), 503).Body.String(), "select the profile in the form")
	check(t, h, uploadAs(t, stranger, otherProfile, src), 303)
	check(t, h, dropped(t, nativeFor(t, "").BRC()), 503)
	asked(t, h, owner, src)
	r := uploadAs(t, user.cookie, askFirst, src)
	r.URL.Path = home(car) + "/reports"
	if to := check(t, h, r, 303).Header().Get("Location"); to != reviewPath {
		t.Error("the upload of an account does not wait", to)
	}
	if n := len(a.waiting.items); n != anonymousCount+2 {
		t.Error(n, "uploads wait")
	}
}

// The password changes after the check and before the save.
func TestDropRechecksAuthorization(t *testing.T) {
	h, db := app(t)
	owner := enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	c, id := parked(t, h, native(t).BRC())
	v, _ := store.VehicleFor(testVIN)
	original := verifyPassword
	t.Cleanup(func() { verifyPassword = original })
	verifyPassword = func(hash, pw string) bool {
		if _, err := db.SetPassword(t.Context(), owner.Value, v, time.Now(), hash, "changed"); err != nil {
			t.Error(err)
		}
		return original(hash, pw)
	}
	w := check(t, h, claim(c, id, secret(password)), 401)
	for _, c := range given(w) {
		if c.Name == cookieName {
			t.Error("opened a session")
		}
	}
	if len(reports(t, db, testVIN)) != 0 {
		t.Fatal("saved with an old password")
	}
}
