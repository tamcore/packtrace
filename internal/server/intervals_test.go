package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/brctest"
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
	return confirmForm(c, path, url.Values{"interval": {interval}, "latest": {latest}})
}

func confirmForm(c *http.Cookie, path string, form url.Values) *http.Request {
	probe := httptest.NewRequest("POST", path, nil)
	probe.AddCookie(c)
	form.Set("binding", binding(probe))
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
	stale.AddCookie(login(t, h, testVIN))
	check(t, h, stale, 409)
	check(t, h, httptest.NewRequest("POST", path+"/intervals", nil), 401)
	for _, latest := range []string{"false", "true"} {
		loc := check(t, h, confirmForm(c, path+"/intervals", bounds(t, latest)), 303).Header().Get("Location")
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

func bounds(t *testing.T, latest string) url.Values {
	t.Helper()
	return firstOf(t, fixture(t, "duplicates.csv"), latest)
}

// firstOf returns the form that confirms the first interval of a recording.
func firstOf(t *testing.T, recording, latest string) url.Values {
	t.Helper()
	r, err := battery.Analyze([]string{recording})
	if err != nil {
		t.Fatal(err)
	}
	iv := r.Intervals[0]
	exact := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	return url.Values{"interval": {"0"}, "latest": {latest}, "algorithm": {r.Algorithm},
		"from": {exact(iv.From)}, "to": {exact(iv.To)}}
}

func TestConfirmStale(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := check(t, h, upload(t, c, fixture(t, "duplicates.csv")), 303).Header().Get("Location")
	body := check(t, h, visit(path, c), 200).Body.String()
	good := bounds(t, "false")
	for _, k := range []string{"algorithm", "from", "to"} {
		if !strings.Contains(body, `name="`+k+`" value="`+good.Get(k)+`"`) {
			t.Fatalf("form lacks %s=%s: %s", k, good.Get(k), body)
		}
	}
	changes := map[string]func(url.Values){
		"older version": func(f url.Values) { f.Set("algorithm", "segments/1") },
		"shifted from":  func(f url.Values) { f.Set("from", good.Get("from")+"1") },
		"shifted to":    func(f url.Values) { f.Set("to", "900.5") },
		"garbage":       func(f url.Values) { f.Set("to", "NaN") },
		"missing":       func(f url.Values) { f.Del("from") },
	}
	for name, change := range changes {
		form := bounds(t, "true")
		change(form)
		w := check(t, h, confirmForm(c, path+"/intervals", form), 409)
		if !strings.Contains(w.Body.String(), "The report changed. Reload and confirm again.") {
			t.Fatal(name, w.Body.String())
		}
	}
	check(t, h, visit(path+"?interval=0", c), 422)
	check(t, h, confirmForm(c, path+"/intervals", good), 303)
	check(t, h, visit(path+"?interval=0", c), 200)
}

func TestShortRestTellsWhatToRecord(t *testing.T) {
	const in, out = ";[8C.BMS] Total accumulated charge (kWh);2000;kWh\n", ";[8C.BMS] Total accumulated discharge (kWh);"
	src := "SECONDS;PID;VALUE;UNITS\n"
	for _, at := range []string{"0", "30", "60"} {
		src += at + ";[8C.BMS] State of charge Display;80;%\n" + at + in + at + out + "-3000;kWh\n"
	}
	rec := brctest.FromLong(src, recorded)
	rec.VIN = testVIN
	h, _ := app(t)
	c := login(t, h, testVIN)
	for _, req := range []*http.Request{upload(t, c, src), upload(t, c, rec.BRC()), dropped(t, rec.BRC(), c),
		public(t, rec.BRC())} {
		w := check(t, h, req, http.StatusUnprocessableEntity)
		contains(t, w.Body.String(), "too small for a measurement",
			"Record a longer drive or charge, or export a snapshot of all sensors")
		if len(given(w)) != 0 {
			t.Error("the failed import opened a vehicle")
		}
	}
}
