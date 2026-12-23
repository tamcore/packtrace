package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func confirmReq(c *http.Cookie, path, interval, latest string) *http.Request {
	probe := httptest.NewRequest("POST", path, nil)
	probe.AddCookie(c)
	form := url.Values{"binding": {binding(probe)}, "interval": {interval}, "latest": {latest}}
	r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(c)
	return r
}

func TestIntervals(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := check(t, h, upload(t, c, fixture(t, "midtrip.csv")), 303).Header().Get("Location")
	body := check(t, h, visit(path, c), 200).Body.String()
	if !strings.Contains(body, "Intervals <em>3</em>") || !strings.Contains(body, "77.1 kWh") ||
		!strings.Contains(body, "pdf?interval=0") {
		t.Fatal(body)
	}
	if b := check(t, h, visit(path+"?interval=1", c), 200).Body.String(); !strings.Contains(b, "Recharge") {
		t.Fatal(b)
	}
	check(t, h, visit(path+"/latest/pdf?interval=2", c), 200)
	for _, q := range []string{"9", "x"} {
		check(t, h, visit(path+"?interval="+q, c), 422)
	}
	check(t, h, confirmReq(c, path+"/intervals", "1", "false"), 400)
}

func TestConfirmAmbiguous(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := check(t, h, upload(t, c, fixture(t, "duplicates.csv")), 303).Header().Get("Location")
	if b := check(t, h, visit(path, c), 200).Body.String(); !strings.Contains(b, "Confirm and select") {
		t.Fatal(b)
	}
	check(t, h, visit(path+"?interval=0", c), 422)
	other := login(t, h, "TEST0000000010001")
	check(t, h, confirmReq(other, path+"/intervals", "0", "false"), 404)
	stale := confirmReq(c, path+"/intervals", "0", "false")
	stale.Header.Del("Cookie")
	stale.AddCookie(other)
	check(t, h, stale, 409)
	check(t, h, httptest.NewRequest("POST", path+"/intervals", nil), 401)
	for _, latest := range []string{"false", "true"} {
		loc := check(t, h, confirmReq(c, path+"/intervals", "0", latest), 303).Header().Get("Location")
		if b := check(t, h, visit(loc, c), 200).Body.String(); !strings.Contains(b, "11.40 kWh") ||
			!strings.Contains(b, "Confirmed by the user") {
			t.Fatal(loc, b)
		}
	}
	check(t, h, visit(path+"/pdf?interval=0", c), 200)
}

func TestResetRowHidesNet(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := check(t, h, upload(t, c, fixture(t, "reset.csv")), 303).Header().Get("Location")
	body := check(t, h, visit(path, c), 200).Body.String()
	if !strings.Contains(body, "<td>Reset</td><td>—</td>") || strings.Contains(body, "-1011.50") {
		t.Fatal(body)
	}
}
