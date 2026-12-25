package server

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/tamcore/packtrace/internal/pgtest"
	"github.com/tamcore/packtrace/internal/store"
)

// importWays has every way to import. Each returns a function that makes the same request again.
var importWays = map[string]func(*testing.T, http.Handler, *store.Store) func() *http.Request{
	"visitor": func(t *testing.T, _ http.Handler, _ *store.Store) func() *http.Request {
		return func() *http.Request { return public(t, native(t).BRC()) }
	},
	"visitor after a question": func(t *testing.T, h http.Handler, _ *store.Store) func() *http.Request {
		c, id := askedPublic(t, h, otherModel(t))
		return func() *http.Request { return publicAnswer(c, id, saveAction, defaultProfile) }
	},
	"several recordings": func(t *testing.T, h http.Handler, _ *store.Store) func() *http.Request {
		c, src := login(t, h, testVIN), zipped(tripAt(t, testVIN, 0).BRC(), tripAt(t, testVIN, 1).BRC())
		return func() *http.Request { return dropped(t, src, c) }
	},
	"form of a vehicle": func(t *testing.T, h http.Handler, _ *store.Store) func() *http.Request {
		c := login(t, h, testVIN)
		return func() *http.Request { return upload(t, c, fixture(t, "snapshot.txt")) }
	},
	"held for a decision": func(t *testing.T, h http.Handler, _ *store.Store) func() *http.Request {
		c, id, _ := asksBatch(t, h, zipped(tripAt(t, testVIN, 0).BRC(), withoutBattery(t, 7)))
		return func() *http.Request { return leave(c, id, "", "2") }
	},
}

func TestFullVolumeRefusesEveryImport(t *testing.T) {
	t.Setenv(pgtest.Env, "")
	measured := store.FreeSpace
	t.Cleanup(func() { store.FreeSpace = measured })
	for name, prepare := range importWays {
		t.Run(name, func(t *testing.T) {
			h, db, dir := openApp(t)
			store.FreeSpace = measured
			send := prepare(t, h, db)
			before := contents(t, dir)
			store.FreeSpace = func(string) (int64, error) { return 0, nil }
			for range 2 {
				c := newClient(t, h)
				w, lines := c.send(send(), http.StatusInsufficientStorage)
				contains(t, w.Body.String(), "no space left", "Nothing was saved", c.id())
				if cause := failed(t, c, w, lines, levelError); cause != string(storeImport)+" (volume full)" {
					t.Error(cause)
				}
			}
			after := contents(t, dir)
			for _, table := range []string{"reports", "summaries"} {
				if !reflect.DeepEqual(after[table], before[table]) {
					t.Error("a refused import changed", table)
				}
			}
			check(t, h, fetch("/readyz"), http.StatusOK)
			login(t, h, siblingVIN)
			store.FreeSpace = measured
			check(t, h, send(), http.StatusSeeOther)
			if len(contents(t, dir)["reports"]) == 0 {
				t.Error("the repeated import saved nothing")
			}
		})
	}
}
