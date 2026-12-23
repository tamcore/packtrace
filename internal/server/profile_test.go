package server

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	defaultProfile = "skoda-enyaq-77@1"
	otherProfile   = "synthetic-b@1"
	siblingVIN     = "TEST0000000010001"
	unconfirmed    = "neither detected from the export nor confirmed"
)

// twoPacks adds a synthetic variant with a larger pack beside the shipped one.
func twoPacks() battery.Registry {
	g := battery.Shipped
	g.Variants = append(slices.Clone(g.Variants), battery.Variant{ID: "synthetic-b", Version: 1,
		Make: "Synthetic", Model: "B", Mapping: g.Variants[0].Mapping, CellGroups: new(108)})
	return g
}

func appWith(t *testing.T, g battery.Registry) (http.Handler, *store.Store) {
	t.Helper()
	_, db := app(t)
	return handler(db, false, g), db
}

func prefer(c *http.Cookie, action, profile string) *http.Request {
	return confirmForm(c, "/profile", url.Values{"action": {action}, "profile": {profile}})
}

func page(t *testing.T, h http.Handler, c *http.Cookie, path string) string {
	t.Helper()
	return check(t, h, visit(path, c), 200).Body.String()
}

func imported(t *testing.T, h http.Handler, c *http.Cookie, src string) string {
	t.Helper()
	return check(t, h, upload(t, c, src), 303).Header().Get("Location")
}

func entry(t *testing.T, db *store.Store, path string) (store.Entry, []string) {
	t.Helper()
	v, _ := store.VehicleFor(testVIN)
	e, raw, err := db.Get(t.Context(), v, strings.TrimPrefix(path, "/reports/"), true)
	if err != nil {
		t.Fatal(err)
	}
	return e, raw
}

func TestImportNeverRemembersProfile(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	contains(t, page(t, h, c, "/"), "Vehicle profile", defaultProfile, "automatic default")
	path := imported(t, h, c, fixture(t, "snapshot.txt"))
	contains(t, page(t, h, c, "/"), "automatic default", "Remember this profile")
	for _, p := range []string{path, path + "/latest"} {
		contains(t, page(t, h, c, p), defaultProfile, "skoda-enyaq-en@1", unconfirmed, "No benchmark")
	}
	e, _ := entry(t, db, path)
	if e.Profile.Provenance != battery.ByDefault || e.Profile.Capacity == nil || e.Profile.Capacity.Value != 77 {
		t.Fatalf("%+v", e.Profile)
	}
	v, _ := store.VehicleFor(testVIN)
	if ref, err := db.Preference(t.Context(), v); err != nil || ref != nil {
		t.Fatal("import changed the preference", ref, err)
	}
}

func TestPreferenceAppliesToFutureImports(t *testing.T) {
	h, db := appWith(t, twoPacks())
	c := login(t, h, testVIN)
	src := fixture(t, "rounded.txt") + "\n[8C.BMS] HV Battery cell voltage #108: 3.70 V"
	check(t, h, prefer(c, "remember", defaultProfile), 303)
	first := imported(t, h, c, src)
	before, raw := entry(t, db, first)
	original, again := page(t, h, c, first), page(t, h, c, first+"/latest")
	check(t, h, prefer(c, "remember", otherProfile), 303)
	contains(t, page(t, h, c, "/"), otherProfile, "Clear remembered profile")
	second := imported(t, h, c, src)
	if page(t, h, c, first) != original || page(t, h, c, first+"/latest") != again {
		t.Fatal("a preference change altered an older report or its recalculation")
	}
	after, rawAfter := entry(t, db, first)
	if !reflect.DeepEqual(before, after) || !slices.Equal(raw, rawAfter) {
		t.Fatal("stored data changed")
	}
	contains(t, again, "A user confirmed", "expects 96 cell groups")
	for _, p := range []string{second, second + "/latest"} {
		body := page(t, h, c, p)
		contains(t, body, otherProfile, "3.70")
		if strings.Contains(body, "The profile expects") {
			t.Error(p, "used the wrong pack")
		}
	}
	check(t, h, prefer(c, "clear", ""), 303)
	third, _ := entry(t, db, imported(t, h, c, src))
	if third.Profile.Provenance != battery.ByDefault || third.Profile.Variant.String() != defaultProfile {
		t.Fatalf("%+v", third.Profile)
	}
}

func TestPreferenceAccess(t *testing.T) {
	var logs bytes.Buffer
	h, db := app(t)
	h = AccessLog(slog.New(slog.NewJSONHandler(&logs, nil)), h)
	c, sibling := login(t, h, testVIN), login(t, h, siblingVIN)
	check(t, h, httptest.NewRequest("POST", "/profile", nil), 401)
	crossed := prefer(c, "remember", defaultProfile)
	crossed.Header.Del("Cookie")
	crossed.AddCookie(sibling)
	check(t, h, crossed, 409)
	foreign := prefer(c, "remember", defaultProfile)
	foreign.Header.Set("Origin", "https://elsewhere.test")
	check(t, h, foreign, 403)
	check(t, h, prefer(c, "remember", otherProfile), 422)
	check(t, h, prefer(c, "", defaultProfile), 400)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	check(t, h, prefer(c, "remember", defaultProfile), 401)
	a, _ := store.VehicleFor(testVIN)
	if ref, err := db.Preference(t.Context(), a); err != nil || ref != nil {
		t.Fatal("rejected request changed the preference", ref, err)
	}
	owner := openWith(t, h, testVIN, password, 303)
	check(t, h, prefer(owner, "remember", defaultProfile), 303)
	contains(t, page(t, h, owner, "/"), "Clear remembered profile")
	contains(t, page(t, h, sibling, "/"), "automatic default")
	if strings.Contains(logs.String(), "skoda") || strings.Contains(logs.String(), "synthetic-b") {
		t.Fatal("log contains a profile choice")
	}
}

func TestUnknownProfileKeepsOriginal(t *testing.T) {
	h, db := appWith(t, twoPacks())
	c := login(t, h, testVIN)
	check(t, h, prefer(c, "remember", otherProfile), 303)
	path := imported(t, h, c, fixture(t, "conflict-start.txt"))
	pair := check(t, h, upload(t, c, fixture(t, "conflict-start.txt"), fixture(t, "conflict-end.txt")), 303).
		Header().Get("Location")
	h = New(db, false)
	contains(t, page(t, h, c, path), otherProfile, "does not contain the profile", "The original report stays")
	if strings.Contains(page(t, h, c, path), path+"/latest") {
		t.Error("offers an impossible recalculation")
	}
	check(t, h, visit(path+"/pdf", c), 200)
	form := dashboardForm("100", "12")
	form.Set("latest", "true")
	for _, r := range []*http.Request{visit(path+"/latest", c), visit(path+"/latest/pdf", c),
		confirmForm(c, pair+"/dashboard", form)} {
		contains(t, check(t, h, r, 422).Body.String(), otherProfile, "The original report stays")
	}
	contains(t, check(t, h, upload(t, c, fixture(t, "snapshot.txt")), 422).Body.String(),
		"does not contain the remembered profile", "Clear remembered profile")
	check(t, h, prefer(c, "clear", ""), 303)
	imported(t, h, c, fixture(t, "snapshot.txt"))
}

func TestFailedImportStoresNothing(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	check(t, h, prefer(c, "remember", defaultProfile), 303)
	check(t, h, upload(t, c, "bad"), 422)
	v, _ := store.VehicleFor(testVIN)
	if list, err := db.List(t.Context(), v); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if ref, err := db.Preference(t.Context(), v); err != nil || ref == nil {
		t.Fatal("failed import changed the preference", err)
	}
}

func TestWideRecordingUsesStoredProfile(t *testing.T) {
	h, db := appWith(t, twoPacks())
	c := login(t, h, testVIN)
	const src = "time;[8C.BMS] State of charge Display (%);[8C.BMS] Total accumulated charge (kWh) (kWh);" +
		"[8C.BMS] Total accumulated discharge (kWh) (kWh);[8C.BMS] HV Battery cell voltage #108 (V);\r\n" +
		"23:59:30.000;80;2000;-3000;3.70;\r\n00:00:30.000;70;2000;-3008;3.70;\r\n"
	check(t, h, prefer(c, "remember", otherProfile), 303)
	large := imported(t, h, c, src)
	check(t, h, prefer(c, "clear", ""), 303)
	small := imported(t, h, c, src)
	for path, want := range map[string]string{large: otherProfile, small: defaultProfile} {
		e, raw := entry(t, db, path)
		if e.Profile.Variant.String() != want || raw[0] != src || e.Energy != "8.00" {
			t.Fatalf("%+v", e)
		}
		for _, p := range []string{path, path + "/latest"} {
			body := page(t, h, c, p)
			contains(t, body, want)
			if strings.Contains(body, "expects 96 cell groups") != (path == small) {
				t.Error(p, "used the wrong pack")
			}
		}
	}
}

func TestPreferenceNeedsDatabase(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(db, false, battery.Shipped)
	v, _ := store.VehicleFor(testVIN)
	if err = db.Remember(t.Context(), v, battery.Shipped.Default, time.Now()); err != nil || db.Close() != nil {
		t.Fatal(err)
	}
	if _, err = a.choice(t.Context(), v); err == nil {
		t.Fatal("an unreadable preference became the default")
	}
}
