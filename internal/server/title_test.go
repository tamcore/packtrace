package server

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func TestTitlesShowNoPrivateText(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	const private = "Synthetic private name"
	scan := fixture(t, "snapshot.txt")
	report := check(t, h, uploadNamed(t, c, private, scan), 303).Header().Get("Location")
	form, undated := minimal(), minimal()
	form.Set(fieldProvider, private)
	undated.Set(fieldProvider, private)
	undated.Set(fieldDate, "")
	test := entered(t, h, c, form)
	title := regexp.MustCompile(`<title>([^<]*)</title>`)
	expect := func(req *http.Request, status int, want string) {
		t.Helper()
		got := title.FindStringSubmatch(check(t, h, req, status).Body.String())
		if got == nil || got[1] != want+" · Packtrace" {
			t.Errorf("%s: title %q, want %q", req.URL, got, want)
		}
	}
	for path, want := range map[string]string{
		"/":                "Vehicle history",
		report:             "Saved report",
		report + "/latest": "Recalculated preview",
		trendPath + "?axis=odometer&report=" + reportID(report): "Battery over time",
		testsPath + "/new": "Enter a battery test",
		test:               "Independent battery test",
		test + "/edit":     "Edit battery test",
		test + "/delete":   "Delete battery test",
	} {
		expect(visit(path, c), 200, want)
	}
	expect(confirmForm(c, testsPath, undated), 422, "Error: Enter a battery test")
	expect(uploadNamed(t, c, strings.Repeat(private, 9), scan), 422, "Error: Vehicle history")
	visitor := &http.Cookie{Name: "x", Value: "x"}
	expect(visit("/", visitor), 200, "Upload a recording")
	expect(visit(publicPath, visitor), 410, "Error: Upload a recording")
	expect(visit("/?page=1", c), 200, "My reports")
	check(t, h, uploadAs(t, c, "review", scan), 303)
	expect(visit("/import", c), 200, "Choose the vehicle profile")
}
