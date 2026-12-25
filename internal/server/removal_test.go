package server

import (
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const removal, preview, private = "/delete", "/latest", "/pdf"

func remove(c *http.Cookie, path string) *http.Request {
	return confirmForm(c, path+removal, url.Values{})
}

func carOf(h http.Handler, c *http.Cookie) string {
	g, _ := h.(*garage)
	return home(g.cars[c.Value])
}

// removalWrites has the deletions that only an account has.
var removalWrites = map[string]request{
	"POST /reports/{id}/delete": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		return remove(c, imported(t, h, c, fixture(t, startFile)))
	},
	"POST /vehicles/{vehicle}/delete": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		return remove(c, carOf(h, c))
	},
}

var removalAnswers = map[string]vehicleAnswer{
	"GET /reports/{id}/delete": {canaryName, get(removal)},
	"POST /reports/{id}/delete": {"Refresh first", func(_ *testing.T, _ http.Handler, _ *store.Store, c *http.Cookie,
		report, _ string) *http.Request {
		return post(report+removal, url.Values{}, c)
	}},
	"GET /vehicles/{vehicle}/delete": {"1 report and 1 battery test", func(_ *testing.T, h http.Handler, _ *store.Store,
		c *http.Cookie, _, _ string) *http.Request {
		return visit(carOf(h, c)+removal, c)
	}},
	"POST /vehicles/{vehicle}/delete": {"1 report and 1 battery test", func(_ *testing.T, h http.Handler,
		_ *store.Store, c *http.Cookie, _, _ string) *http.Request {
		return remove(c, carOf(h, c))
	}},
}

// B and the history of the VIN have the same VIN and the same recording.
func TestAccountDeletesOnlyItsOwnReport(t *testing.T) {
	h, db, _ := openApp(t)
	a, b := newcomer(t, db, loginA), newcomer(t, db, "bert")
	v := a.add(t, db, testVIN)
	mine, kept := saveFor(t, h, a.cookie, v, canaryName), saveFor(t, h, a.cookie, v, "Stays")
	theirs := saveFor(t, h, b.cookie, b.add(t, db, testVIN), neighbourName)
	visitor := login(t, h, testVIN)
	public := imported(t, h, visitor, fixture(t, startFile))
	others := func() (out []string) {
		for path, c := range map[string]*http.Cookie{theirs: b.cookie, public: visitor} {
			pdf := page(t, h, c, path+private)
			text := printed(t, pdf)[len(pdf):] // the metadata before it has the present time
			out = append(out, page(t, h, c, path), page(t, h, c, path+preview), text)
		}
		slices.Sort(out)
		return out
	}
	before := others()
	contains(t, page(t, h, a.cookie, mine), `href="`+mine+removal+`"`, "Delete report")
	body := page(t, h, a.cookie, mine+removal)
	contains(t, body, "Delete this report?", canaryName, "Vehicle 1 · VIN ending 0001", "original files",
		`action="`+mine+removal+`"`, `href="`+mine+`">Keep report`)
	check(t, h, post(mine+removal, url.Values{}, a.cookie), http.StatusConflict)
	admin := chief(t, db).cookie
	check(t, h, visit(mine+removal, admin), http.StatusNotFound)
	check(t, h, remove(admin, mine), http.StatusNotFound)
	contains(t, page(t, h, a.cookie, mine), canaryName)
	if to := check(t, h, remove(a.cookie, mine), 303).Header().Get("Location"); to != home(v) {
		t.Error("leads to", to)
	}
	for _, view := range []string{"", preview, private, preview + private, removal} {
		check(t, h, visit(mine+view, a.cookie), http.StatusNotFound)
	}
	check(t, h, remove(a.cookie, mine), http.StatusNotFound)
	body = page(t, h, a.cookie, home(v))
	contains(t, body, "Stays", "Saved reports <em>1</em>")
	lacks(t, body, canaryName)
	check(t, h, visit(kept, a.cookie), http.StatusOK)
	if !reflect.DeepEqual(others(), before) {
		t.Error("another history changed")
	}
}

// Everyone who knows the VIN of an unprotected vehicle can have such a session.
func TestVehicleSessionDeletesNoReport(t *testing.T) {
	with, _, _ := openApp(t)
	without, _ := app(t)
	for name, h := range map[string]http.Handler{"with accounts": with, "without accounts": without} {
		t.Run(name, func(t *testing.T) {
			c := login(t, h, testVIN)
			path := imported(t, h, c, fixture(t, startFile))
			check(t, h, visit(path+removal, c), http.StatusNotFound)
			check(t, h, remove(c, path), http.StatusNotFound)
			lacks(t, page(t, h, c, path), "Delete report", path+removal)
			lacks(t, page(t, h, c, "/"), "Remove vehicle")
		})
	}
}

func TestOnlyAnEmptyVehicleIsRemoved(t *testing.T) {
	h, db, dir := openApp(t)
	a := newcomer(t, db, loginA)
	v, other := a.add(t, db, testVIN), a.add(t, db, siblingVIN)
	check(t, h, rename(a.cookie, home(v), familyCar), 303)
	report := saveFor(t, h, a.cookie, v, canaryName)
	entry := check(t, h, confirmForm(a.cookie, home(v)+testsPath, minimal()), 303).Header().Get("Location")
	contains(t, page(t, h, a.cookie, home(v)), `href="`+home(v)+removal+`"`, "Remove vehicle")
	refused := func(left string) {
		t.Helper()
		body := page(t, h, a.cookie, home(v)+removal)
		contains(t, body, "Only an empty vehicle can be removed", "still has "+left)
		lacks(t, body, `action="`+home(v)+removal+`"`)
		before := contents(t, dir)
		body = check(t, h, remove(a.cookie, home(v)), http.StatusConflict).Body.String()
		contains(t, body, "Nothing was removed", "still has "+left)
		if !reflect.DeepEqual(contents(t, dir), before) {
			t.Error("a refused removal changed something")
		}
	}
	refused("1 report and 1 battery test")
	check(t, h, remove(a.cookie, report), 303)
	refused("1 battery test")
	check(t, h, confirmForm(a.cookie, entry+removal, revised(url.Values{}, "1")), 303)
	contains(t, page(t, h, a.cookie, home(v)+removal), "Remove this vehicle?", familyCar+" · Vehicle 1",
		`action="`+home(v)+removal+`"`)
	if to := check(t, h, remove(a.cookie, home(v)), 303).Header().Get("Location"); to != "/" {
		t.Error("leads to", to)
	}
	check(t, h, visit(home(v), a.cookie), http.StatusNotFound)
	body := page(t, h, a.cookie, "/")
	contains(t, body, home(other))
	lacks(t, body, home(v), familyCar)
	if again := a.add(t, db, testVIN); again.Number != 3 || again.Name != "" {
		t.Errorf("the VIN came back as %+v", again)
	}
}

// An upload that waits for a decision ends with its vehicle, so that its file does not stay in memory.
func TestRemovedVehicleKeepsNoUpload(t *testing.T) {
	_, db, _ := openApp(t)
	a := newApp(db, false, battery.Shipped)
	a.accounts = true
	h, p := a.routes(), newcomer(t, db, loginA)
	v, other := p.add(t, db, testVIN), p.add(t, db, siblingVIN)
	r := uploadAs(t, p.cookie, askFirst, fixture(t, startFile))
	r.URL.Path = home(v) + "/reports"
	check(t, h, r, 303)
	key := binding(visit("/", p.cookie))
	check(t, h, remove(p.cookie, home(other)), 303)
	if _, ok := a.waiting.get(key); !ok {
		t.Fatal("the upload of another vehicle is gone")
	}
	check(t, h, remove(p.cookie, home(v)), 303)
	if _, ok := a.waiting.get(key); ok {
		t.Error("the upload still waits")
	}
}

func TestLogOfARemovalNamesNothing(t *testing.T) {
	h, db, _ := openApp(t)
	a := newcomer(t, db, loginA)
	v := a.add(t, db, testVIN)
	check(t, h, rename(a.cookie, home(v), familyCar), 303)
	report := saveFor(t, h, a.cookie, v, canaryName)
	client := newClient(t, h)
	for _, path := range []string{report, home(v)} {
		_, lines := client.send(remove(a.cookie, path), 303)
		if len(lines) != 1 || lines[0]["account"] != a.ID || lines[0]["path"] != path+removal {
			t.Error(lines)
		}
	}
	lacks(t, client.log.String(), familyCar, canaryName, testVIN)
}
