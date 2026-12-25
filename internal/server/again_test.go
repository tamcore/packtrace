package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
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
	h := garageOf(t, f.db, f.a.routes())
	c := login(t, h, testVIN)
	id := asked(t, h, c, fixture(t, startFile))
	f.step = func() *http.Request { return answer(c, id, saveAction, otherProfile) }
	return f
}

// visited has the public upload of a visitor.
func visited(t *testing.T) failing {
	t.Helper()
	f := newFailing(t, battery.Shipped)
	c, id := askedPublic(t, f.a.routes(), otherModel(t))
	f.step = func() *http.Request { return publicAnswer(c, id, saveAction, defaultProfile) }
	return f
}

func nameless(t *testing.T) failing {
	t.Helper()
	f := newFailing(t, battery.Shipped)
	h := garageOf(t, f.db, f.a.routes())
	c := login(t, h, testVIN)
	id, _ := unplaced(t, h, c, nativeFor(t, "").BRC())
	f.step = func() *http.Request { return choose(c, id, ownedCar(t, f.db, testVIN).Key, "") }
	return f
}

// saved returns the IDs of all reports.
func (f failing) saved(t *testing.T) []string {
	t.Helper()
	list, _, err := f.db.AllEntries(t.Context(), false, 1)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(list))
	for i, e := range list {
		out[i] = e.Report.ID
	}
	return out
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
	const saves = "summaries"
	for name, c := range map[string]struct {
		prepare func(*testing.T) failing
		table   string // its statements fail
	}{
		"save after the review":                 {reviewed, saves},
		"save after the question for a vehicle": {nameless, saves},
		"profile of the vehicle":                {nameless, "profile_preferences"},
		"save of a public report":               {visited, saves},
	} {
		t.Run(name, func(t *testing.T) {
			f := c.prepare(t)
			h, before := f.a.routes(), f.one(t)
			hide(t, f.dir, c.table)
			check(t, h, f.step(), http.StatusInternalServerError)
			if p := f.one(t); p.id != before.id || p.timer != before.timer || p.taken {
				t.Fatal("not the same upload, or not its remaining time")
			}
			reveal(t, f.dir, c.table)
			check(t, h, f.step(), http.StatusSeeOther)
			if n := len(f.saved(t)); n != 1 || len(f.a.waiting.items) != 0 {
				t.Error(n, "reports,", len(f.a.waiting.items), "uploads wait")
			}
			check(t, h, f.step(), http.StatusGone)
		})
	}
}

// A server of PostgreSQL can commit and then lose the connection.
func TestLostAnswerOfACommitSavesOneReport(t *testing.T) {
	for name, prepare := range map[string]func(*testing.T) failing{
		"after the review": reviewed, "file without a VIN": nameless, "public report": visited} {
		t.Run(name, func(t *testing.T) {
			f, lost := prepare(t), false
			t.Cleanup(func() { store.AfterCommit = func() error { return nil } })
			store.AfterCommit = func() error {
				if lost || len(f.saved(t)) == 0 {
					return nil
				}
				lost = true
				return errors.New("connection lost")
			}
			h := f.a.routes()
			check(t, h, f.step(), http.StatusInternalServerError)
			first := f.saved(t)
			if f.one(t); !lost || len(first) != 1 {
				t.Fatal("the commit must succeed", lost, len(first))
			}
			to := check(t, h, f.step(), http.StatusSeeOther).Header().Get("Location")
			if !slices.Equal(f.saved(t), first) {
				t.Error("another report")
			}
			id := reportID(reportPath(to))
			if link, ok := strings.CutPrefix(to, linkPath); ok {
				var err error
				if id, err = f.db.Linked(t.Context(), link); err != nil {
					t.Fatal(err)
				}
			}
			if id != first[0] {
				t.Error("the answer leads to", to)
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

// The removal of the vehicle, the end of the session and the time limit also remove an upload that a request works on.
func TestTakenUploadDoesNotReturnAfterItsEnd(t *testing.T) {
	w, end := newWaiting(), time.Now().Add(time.Hour)
	for name, remove := range map[string]func(){
		"removed vehicle": func() { w.dropVehicle("v") },
		"end of session":  func() { w.drop("k") },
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
