package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

// failing is an app with an upload that waits. step repeats the answer of the user.
type failing struct {
	a    appServer
	db   *store.Store
	dir  string
	step func() *http.Request
}

func newFailing(t *testing.T, profiles battery.Registry) failing {
	t.Helper()
	dir := t.TempDir()
	db, err := openStore(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return failing{a: newApp(db, false, profiles), db: db, dir: dir}
}

// one returns the only upload that waits.
func (f failing) one(t *testing.T) pending {
	t.Helper()
	if len(f.a.waiting.items) != 1 {
		t.Fatal(len(f.a.waiting.items), "uploads wait")
	}
	for _, p := range f.a.waiting.items {
		return p
	}
	return pending{}
}

func reviewed(t *testing.T) failing {
	t.Helper()
	f := newFailing(t, twoPacks())
	h := f.a.routes()
	c := login(t, h, testVIN)
	id := asked(t, h, c, fixture(t, startFile))
	f.step = func() *http.Request { return answer(c, id, saveAction, otherProfile) }
	return f
}

func protected(t *testing.T) failing {
	t.Helper()
	f := newFailing(t, battery.Shipped)
	h := f.a.routes()
	enroll(t, h, testVIN, setupCode(t, f.db, testVIN), password, http.StatusSeeOther)
	c, id := parked(t, h, native(t).BRC())
	f.step = func() *http.Request { return claim(c, id, secret(password)) }
	return f
}

// opened is protected, but the browser has opened the vehicle in the meantime.
func opened(t *testing.T) failing {
	t.Helper()
	f := protected(t)
	step, c := f.step, openWith(t, f.a.routes(), testVIN, password, http.StatusSeeOther)
	f.step = func() *http.Request {
		r := step()
		r.AddCookie(c)
		return r
	}
	return f
}

func nameless(t *testing.T) failing {
	t.Helper()
	f := newFailing(t, battery.Shipped)
	c, id := parked(t, f.a.routes(), nativeFor(t, "").BRC())
	f.step = func() *http.Request { return claim(c, id, named17(testVIN)) }
	return f
}

// reveal undoes hide.
func reveal(t *testing.T, dir, table string) {
	t.Helper()
	db, _ := direct(t, dir)
	if _, err := db.ExecContext(t.Context(), "ALTER TABLE hidden RENAME TO "+table); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
}

func TestUploadWaitsAgainAfterAFailure(t *testing.T) {
	t.Parallel()
	const saves, unlocks, profiles = "summaries", "sessions", "profile_preferences"
	for name, c := range map[string]struct {
		prepare func(*testing.T) failing
		table   string // its statements fail
	}{
		"save after the review":           {reviewed, saves},
		"profile before the unlock":       {protected, profiles},
		"unlock":                          {protected, unlocks},
		"save after the unlock":           {protected, saves},
		"profile in the open vehicle":     {opened, profiles},
		"save in the open vehicle":        {opened, saves},
		"unlock for a file without a VIN": {nameless, unlocks},
		"save for a file without a VIN":   {nameless, saves},
	} {
		t.Run(name, func(t *testing.T) {
			f := c.prepare(t)
			h, before := f.a.routes(), f.one(t)
			hide(t, f.dir, c.table)
			w := check(t, h, f.step(), http.StatusInternalServerError)
			if p := f.one(t); p.id != before.id || p.timer != before.timer || p.taken {
				t.Fatal("not the same upload, or not its remaining time")
			}
			reveal(t, f.dir, c.table)
			again := f.step()
			for _, k := range given(w) { // the browser has the session that the failed request opened
				if k.Name == cookieName && k.MaxAge > 0 {
					again.AddCookie(k)
				}
			}
			check(t, h, again, http.StatusSeeOther)
			if list := reports(t, f.db, testVIN); len(list) != 1 || len(f.a.waiting.items) != 0 {
				t.Error(len(list), "reports,", len(f.a.waiting.items), "uploads wait")
			}
			check(t, h, f.step(), http.StatusGone)
		})
	}
}

// A server of PostgreSQL can commit and then lose the connection.
func TestLostAnswerOfACommitSavesOneReport(t *testing.T) {
	for name, prepare := range map[string]func(*testing.T) failing{
		"snapshot after the review": reviewed, "recording after the unlock": protected, "file without a VIN": nameless} {
		t.Run(name, func(t *testing.T) {
			f, lost := prepare(t), false
			t.Cleanup(func() { store.AfterCommit = func() error { return nil } })
			store.AfterCommit = func() error {
				if lost || len(reports(t, f.db, testVIN)) == 0 {
					return nil
				}
				lost = true
				return errors.New("connection lost")
			}
			h := f.a.routes()
			w := check(t, h, f.step(), http.StatusInternalServerError)
			saved := reports(t, f.db, testVIN)
			if f.one(t); !lost || len(saved) != 1 {
				t.Fatal("the commit must succeed", lost, len(saved))
			}
			again := f.step()
			for _, k := range given(w) {
				if k.Name == cookieName && k.MaxAge > 0 {
					again.AddCookie(k)
				}
			}
			to := check(t, h, again, http.StatusSeeOther).Header().Get("Location")
			if n := len(reports(t, f.db, testVIN)); n != 1 || !strings.Contains(to, saved[0].ID) {
				t.Error(n, "reports, and the answer leads to", to)
			}
		})
	}
}

// After the first failure, the user selects another vehicle, and this answer is lost too.
func TestLostAnswersForTwoVehiclesSaveOneReportEach(t *testing.T) {
	h, db, _ := openApp(t)
	a := newcomer(t, db, loginA)
	one, two := a.add(t, db, testVIN), a.add(t, db, siblingVIN)
	id, _ := unplaced(t, h, a.cookie, fixture(t, startFile))
	total := func() int { return count(t, db, one) + count(t, db, two) }
	seen := 0
	t.Cleanup(func() { store.AfterCommit = func() error { return nil } })
	store.AfterCommit = func() error {
		if n := total(); n > seen {
			seen = n
			return errors.New("connection lost")
		}
		return nil
	}
	for _, c := range []struct {
		v      store.Vehicle
		status int
	}{{one, 500}, {two, 500}, {two, 303}} {
		check(t, h, choose(a.cookie, id, c.v.Key, ""), c.status)
	}
	if count(t, db, one) != 1 || count(t, db, two) != 1 {
		t.Error(count(t, db, one), count(t, db, two), "reports, want one for each vehicle")
	}
}

func TestUploadWaitsAgainAfterACancelledRequest(t *testing.T) {
	f := reviewed(t)
	h, req := f.a.routes(), f.step()
	ctx, cancel := context.WithCancel(req.Context())
	check(t, h, req.WithContext(&afterCheck{ctx, cancel}), http.StatusInternalServerError)
	if f.one(t); len(reports(t, f.db, testVIN)) != 0 {
		t.Fatal("saved after the cancellation")
	}
	check(t, h, f.step(), http.StatusSeeOther)
}

// A new password, the end of the session and the time limit remove an upload also while a request works on it.
func TestTakenUploadDoesNotReturnAfterItsEnd(t *testing.T) {
	w, end := newWaiting(), time.Now().Add(time.Hour)
	for name, remove := range map[string]func(){
		"password change": func() { w.dropVehicle("v") },
		"closed vehicle":  func() { w.drop("k") },
		"time limit":      func() { w.end("k", "1", false) },
	} {
		if !w.hold("k", pending{id: "1", vehicle: "v"}, end) || !w.take("k", "1") {
			t.Fatal(name)
		}
		if _, ok := w.get("k"); ok || w.take("k", "1") {
			t.Error("two requests can save one upload")
		}
		remove()
		if w.end("k", "1", true); len(w.items) != 0 {
			t.Error(name, "but the upload waits again")
		}
	}
	w.hold("k", pending{id: "1"}, end)
	w.take("k", "1")
	w.hold("k", pending{id: "2"}, end)
	w.end("k", "1", false)
	if p, ok := w.get("k"); !ok || p.id != "2" {
		t.Error("the end of the earlier request removed the next upload")
	}
}
