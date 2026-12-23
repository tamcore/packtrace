package server

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	testsPath     = "/tests"
	fieldDate     = "date"
	fieldProvider = "provider"
	fieldMethod   = "method"
	fieldOdometer = "odometer"
	fieldRevision = "revision"
	testCompany   = "Example Battery Test"
	testDay       = "2000-01-30"
)

func minimal() url.Values {
	return url.Values{fieldDate: {testDay}, fieldProvider: {testCompany}}
}

// matchingForm is an entry with the same capacity kind, method and window as a projection of Packtrace.
func matchingForm() url.Values {
	method, window := battery.OwnMethod()
	form := minimal()
	for k, v := range map[string]string{fieldMethod: method, "window": window, fieldOdometer: "6000", "health": "87.5",
		"usable_current": "70", "usable_new": "80", "net_current": "72.5"} {
		form.Set(k, v)
	}
	return form
}

func revised(form url.Values, revision string) url.Values {
	form.Set(fieldRevision, revision)
	return form
}

func entered(t *testing.T, h http.Handler, c *http.Cookie, form url.Values) string {
	t.Helper()
	return check(t, h, confirmForm(c, testsPath, form), 303).Header().Get("Location")
}

func storedTests(t *testing.T, db *store.Store) []store.TestEntry {
	t.Helper()
	v, _ := store.VehicleFor(testVIN)
	list, err := db.Tests(t.Context(), v)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestEnterEditAndDeleteTest(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	contains(t, page(t, h, c, "/"), `href="/tests/new"`, "Independent battery tests <em>0</em>")
	contains(t, page(t, h, c, "/tests/new"), battery.EnteredLabel, `type="date"`)
	path := entered(t, h, c, minimal())
	body := page(t, h, c, path)
	contains(t, body, testCompany, "30 Jan 2000", "Not stated", battery.EnteredLabel, "no report to compare")
	if strings.Contains(body, "0 km") || strings.Contains(body, "0 kWh") || strings.Contains(body, "0%") {
		t.Error("a missing value became zero")
	}
	contains(t, page(t, h, c, "/"), `href="`+path+`"`, battery.EnteredLabel, "Independent battery tests <em>1</em>",
		"Saved reports <em>0</em>")

	check(t, h, confirmForm(c, path, revised(matchingForm(), "1")), 303)
	contains(t, page(t, h, c, path), "87.5%", "70 kWh", "80 kWh", "6000 km")
	contains(t, page(t, h, c, path+"/edit"), `value="87.5"`, `value="6000"`, `value="`+testDay+`"`,
		`name="revision" value="2"`)

	contains(t, page(t, h, c, path+"/delete"), "Delete this entry?", testCompany, `method="post"`)
	if len(storedTests(t, db)) != 1 {
		t.Fatal("the confirmation page deleted the entry")
	}
	check(t, h, confirmForm(c, path+"/delete", revised(url.Values{}, "2")), 303)
	check(t, h, visit(path, c), 404)
	if len(storedTests(t, db)) != 0 {
		t.Fatal("entry not deleted")
	}
}

func TestRejectedTestKeepsInput(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	dayAfterTomorrow := time.Now().UTC().AddDate(0, 0, 2).Format(time.DateOnly)
	for name, s := range map[string][3]string{
		"future":         {fieldDate, dayAfterTomorrow, "future"},
		"no date":        {fieldDate, "", "valid test date"},
		"no provider":    {fieldProvider, " ", "enter the provider"},
		"line break":     {fieldProvider, "a\nb", "printable characters"},
		"long provider":  {fieldProvider, strings.Repeat("x", 81), "at most 80"},
		"long method":    {fieldMethod, strings.Repeat("🔋", 161), "at most 160"},
		"not a number":   {"health", "NaN", "state of health as a number"},
		"exponent":       {"net_new", "7e1", "net capacity as a number"},
		"comma":          {"gross_current", "75,5", "gross capacity as a number"},
		"zero":           {"usable_new", "0", "between 0.1 and 1000"},
		"odometer parts": {fieldOdometer, "12.5", "odometer reading as a whole number"},
		"huge odometer":  {fieldOdometer, "99999999999999999999", "odometer reading as a whole number"},
	} {
		form := matchingForm()
		form.Set(s[0], s[1])
		body := check(t, h, confirmForm(c, testsPath, form), 422).Body.String()
		if !strings.Contains(body, s[2]) || !strings.Contains(body, `role="alert"`) ||
			!strings.Contains(body, `value="72.5"`) {
			t.Errorf("%s: no message %q or input lost", name, s[2])
		}
	}
	form := minimal()
	form.Set(fieldMethod, strings.Repeat("x", testFormLimit))
	check(t, h, confirmForm(c, testsPath, form), 400)
	if len(storedTests(t, db)) != 0 {
		t.Fatal("stored a rejected entry")
	}
}

func TestTestTextIsEscapedAndNeverLogged(t *testing.T) {
	var logs bytes.Buffer
	h, _ := app(t)
	h = AccessLog(slog.New(slog.NewJSONHandler(&logs, nil)), h)
	c := login(t, h, testVIN)
	form := minimal()
	form.Set(fieldProvider, "<b>https://shop.test/x</b>")
	path := entered(t, h, c, form)
	for _, p := range []string{"/", path, path + "/edit", path + "/delete"} {
		body := page(t, h, c, p)
		if !strings.Contains(body, "&lt;b&gt;https://shop.test/x&lt;/b&gt;") ||
			strings.Contains(body, `href="https://shop.test`) || strings.Contains(body, "style=") {
			t.Errorf("%s renders the provider as markup", p)
		}
	}
	if strings.Contains(logs.String(), "shop.test") || strings.Contains(logs.String(), testDay) {
		t.Error("the access log contains an entry")
	}
}

func TestTestAccess(t *testing.T) {
	h, db := app(t)
	c, sibling := login(t, h, testVIN), login(t, h, siblingVIN)
	path := entered(t, h, c, minimal())
	changes := func(c *http.Cookie) map[string]*http.Request {
		return map[string]*http.Request{"edit": confirmForm(c, path, revised(matchingForm(), "1")),
			"delete": confirmForm(c, path+"/delete", revised(url.Values{}, "1"))}
	}
	for _, p := range []string{path, path + "/edit", path + "/delete"} {
		check(t, h, visit(p, sibling), 404)
		check(t, h, httptest.NewRequest("GET", p, nil), 404)
	}
	check(t, h, httptest.NewRequest("GET", "/tests/new", nil), 404)
	for _, req := range changes(sibling) {
		check(t, h, req, 404)
	}
	for _, req := range changes(c) {
		req.Header.Del("Cookie")
		req.AddCookie(sibling)
		check(t, h, req, 409)
	}
	for _, req := range changes(c) {
		req.Header.Set("Origin", "https://elsewhere.test")
		check(t, h, req, 403)
	}
	if strings.Contains(page(t, h, sibling, "/"), testCompany) {
		t.Error("history shows an entry of another VIN")
	}
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	check(t, h, confirmForm(c, testsPath, minimal()), 401)
	for _, req := range changes(c) {
		check(t, h, req, 401)
	}
	owner := openWith(t, h, testVIN, password, 303)
	page(t, h, owner, path)
	check(t, h, confirmForm(owner, "/close", url.Values{}), 303)
	check(t, h, visit(path, owner), 404)
	for _, req := range changes(owner) {
		check(t, h, req, 401)
	}
	if list := storedTests(t, db); len(list) != 1 || list[0].Revision != 1 {
		t.Fatal("a rejected request changed the entry", list)
	}
}

func TestStaleTestForm(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	path := entered(t, h, c, minimal())
	check(t, h, confirmForm(c, path, revised(matchingForm(), "1")), 303)
	for _, revision := range []string{"1", "", "x"} {
		check(t, h, confirmForm(c, path, revised(minimal(), revision)), 409)
		check(t, h, confirmForm(c, path+"/delete", revised(url.Values{}, revision)), 409)
	}
	if list := storedTests(t, db); len(list) != 1 || list[0].Health == nil {
		t.Fatal("a stale form changed the entry", list)
	}
}

func TestTestComparison(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	check(t, h, uploadNamed(t, c, tripName, fixture(t, startFile), fixture(t, "end.txt")), 303)
	imported(t, h, c, fixture(t, "snapshot.txt"))
	imported(t, h, c, fixture(t, "snapshot.txt"))
	contains(t, page(t, h, c, entered(t, h, c, matchingForm())), tripName, "71.1 kWh usable capacity",
		"Packtrace figure is 1.1 kWh higher", "2 days after the test", "300 km more", "No uncertainty is known",
		"2 reports: What the vehicle estimate covers is undocumented")
	none := page(t, h, c, entered(t, h, c, minimal()))
	contains(t, none, "No comparison", "1 report: The report estimates usable capacity")
	if strings.Contains(none, "Packtrace figure is") {
		t.Error("compared without a capacity")
	}
}

func TestContradictoryTestIsKept(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	form := matchingForm()
	form.Set("health", "99")
	form.Set("net_current", "60")
	contains(t, page(t, h, c, entered(t, h, c, form)), "do not fit the entered state of health of 99%",
		"net 60 kWh is below usable 70 kWh", "Packtrace changed nothing")
	if e := storedTests(t, db)[0]; *e.Health != 99 || *e.Net.Current != 60 {
		t.Fatal("entry corrected", e)
	}
}

func TestReportsNeverContainTests(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := imported(t, h, c, fixture(t, "snapshot.txt"))
	pages := []string{path + "/pdf?sanitized=1", path + "/pdf", path}
	before := make([]string, 0, len(pages))
	for _, p := range pages {
		before = append(before, page(t, h, c, p))
	}
	entered(t, h, c, matchingForm())
	for i, p := range pages {
		// The PDF library orders some objects at random, so its output can only be compared by size.
		if got := page(t, h, c, p); got != before[i] && (i > 1 || len(got) != len(before[i])) {
			t.Errorf("%s changed with an entered test", p)
		}
	}
}

// trigger runs f when the server starts to read the form, which is after its first session check.
type trigger struct {
	io.Reader
	f func()
}

func (r *trigger) Read(p []byte) (int, error) {
	if r.f != nil {
		r.f()
		r.f = nil
	}
	return r.Reader.Read(p)
}

func endedSession(t *testing.T, h http.Handler, db *store.Store, req *http.Request, revoke func() error) {
	t.Helper()
	before := storedTests(t, db)
	hook := &trigger{req.Body, func() {
		if err := revoke(); err != nil {
			t.Error(err)
		}
	}}
	req.Body = io.NopCloser(hook)
	check(t, h, req, 401)
	if hook.f != nil {
		t.Fatal("session not revoked")
	}
	if got := storedTests(t, db); !reflect.DeepEqual(got, before) {
		t.Errorf("got %+v, want %+v", got, before)
	}
}

func TestSessionThatEndsDuringTheFormChangesNothing(t *testing.T) {
	v, _ := store.VehicleFor(testVIN)
	requests := map[string]func(*http.Cookie, string) *http.Request{
		"add": func(c *http.Cookie, _ string) *http.Request { return confirmForm(c, testsPath, matchingForm()) },
		"edit": func(c *http.Cookie, path string) *http.Request {
			return confirmForm(c, path, revised(matchingForm(), "1"))
		},
		"delete": func(c *http.Cookie, path string) *http.Request {
			return confirmForm(c, path+"/delete", revised(url.Values{}, "1"))
		},
	}
	for name, request := range requests {
		t.Run(name+" after close", func(t *testing.T) {
			h, db := app(t)
			c := login(t, h, testVIN)
			req := request(c, entered(t, h, c, minimal()))
			endedSession(t, h, db, req, func() error { return db.Lock(t.Context(), c.Value) })
		})
		t.Run(name+" after a password change", func(t *testing.T) {
			h, db := app(t)
			c := login(t, h, testVIN)
			req := request(c, entered(t, h, c, minimal()))
			code, hash := setupCode(t, db, testVIN), store.HashPassword(password)
			endedSession(t, h, db, req, func() error {
				_, err := db.Enroll(t.Context(), v, code, hash, time.Now())
				return err
			})
		})
	}
}

func TestTestsNeedDatabase(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	path := entered(t, h, c, minimal())
	list := storedTests(t, db)
	if path != testsPath+"/"+list[0].ID {
		t.Fatal(path)
	}
	check(t, h, visit("/tests/unknown", c), 404)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	check(t, h, confirmForm(c, testsPath, minimal()), 401)
}
