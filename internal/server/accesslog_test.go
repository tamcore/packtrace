package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/brctest"
	"github.com/tamcore/packtrace/internal/store"
)

func logged(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("invalid log line %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func TestAccessLogRecordsRouteStatusAndVIN(t *testing.T) {
	var buf bytes.Buffer
	h, _ := app(t)
	h = AccessLog(slog.New(slog.NewJSONHandler(&buf, nil)), h)

	form := url.Values{"vin": {testVIN}}
	req := httptest.NewRequest("POST", "/open", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	cookie := given(rec)[0]

	req = httptest.NewRequest("GET", "/reports/abc123?x=secret", nil)
	req.AddCookie(cookie)
	h.ServeHTTP(httptest.NewRecorder(), req)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/nope", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/healthz", nil))

	lines := logged(t, &buf)
	if len(lines) != 3 {
		t.Fatalf("want 3 access lines without probes, got %d: %s", len(lines), buf.String())
	}
	open, show, miss := lines[0], lines[1], lines[2]
	if open["path"] != "/open" || open["status"] != float64(http.StatusSeeOther) ||
		open["vin"] != testVIN {
		t.Fatalf("open line: %v", open)
	}
	if show["path"] != "/reports/abc123" || show["vin"] != testVIN || show["vehicle"] != nil {
		t.Fatalf("show line: %v", show)
	}
	for _, leak := range []string{"secret", cookie.Value} {
		if strings.Contains(buf.String(), leak) {
			t.Fatalf("log leaks %q: %s", leak, buf.String())
		}
	}
	if miss["path"] != "/nope" || miss["status"] != float64(http.StatusNotFound) {
		t.Fatalf("unmatched line: %v", miss)
	}
	for _, k := range []string{"method", "bytes", "duration_ms"} {
		if _, ok := open[k]; !ok {
			t.Fatalf("missing %s in %v", k, open)
		}
	}
}

func TestAccessLogRecordsClientFields(t *testing.T) {
	var buf bytes.Buffer
	h := AccessLog(slog.New(slog.NewJSONHandler(&buf, nil)), http.NotFoundHandler())

	req := httptest.NewRequest("POST", "http://packtrace.example/x", strings.NewReader("vin=x"))
	req.RemoteAddr = "203.0.113.7:4242"
	req.Header.Set("User-Agent", "test-agent/1.0")
	req.Header.Set("X-Forwarded-For", "198.51.100.1, 203.0.113.7")
	req.Header.Set("X-Real-IP", "198.51.100.1")
	req.Header.Set("Referer", "https://packtrace.example/")
	h.ServeHTTP(httptest.NewRecorder(), req)
	bare := httptest.NewRequest("GET", "/x", nil)
	bare.RemoteAddr = "@"
	bare.Host = ""
	h.ServeHTTP(httptest.NewRecorder(), bare)

	lines := logged(t, &buf)
	full, empty := lines[0], lines[1]
	want := map[string]any{
		"remote_ip": "203.0.113.7", "user_agent": "test-agent/1.0",
		"x_forwarded_for": "198.51.100.1, 203.0.113.7", "x_real_ip": "198.51.100.1",
		"referer": "https://packtrace.example/", "host": "packtrace.example",
		"proto": "HTTP/1.1", "content_length": float64(5),
	}
	for k, v := range want {
		if full[k] != v {
			t.Fatalf("%s = %v, want %v in %v", k, full[k], v, full)
		}
	}
	for _, k := range []string{"user_agent", "x_forwarded_for", "x_real_ip", "referer", "host"} {
		if _, ok := empty[k]; ok {
			t.Fatalf("empty %s logged: %v", k, empty)
		}
	}
	if empty["remote_ip"] != "@" || empty["content_length"] != float64(0) {
		t.Fatalf("bare line: %v", empty)
	}
}

func TestAccessLogRecordsVINOnClose(t *testing.T) {
	var buf bytes.Buffer
	h, _ := app(t)
	c := login(t, h, testVIN)
	h = AccessLog(slog.New(slog.NewJSONHandler(&buf, nil)), h)
	check(t, h, post("/close", nil, c), http.StatusSeeOther)
	if line := logged(t, &buf)[0]; line["vin"] != testVIN {
		t.Fatalf("close line: %v", line)
	}
}

// onlySessionVIN checks the unchanged log lines. A VIN can only be the value of the field "vin", and no other
// metadata of a recording or an archive can be there. It returns this field of every line.
func onlySessionVIN(t *testing.T, buf *bytes.Buffer) []string {
	t.Helper()
	raw := strings.Split(strings.TrimSpace(buf.String()), "\n")
	out := make([]string, len(raw))
	for i, m := range logged(t, buf) {
		out[i], _ = m["vin"].(string)
		line := strings.ToUpper(raw[i])
		for _, vin := range []string{testVIN, siblingVIN} {
			want := 0
			if out[i] == vin {
				want = 1
			}
			if n := strings.Count(line, vin); n != want {
				t.Errorf("%d times %s in %s", n, vin, raw[i])
			}
		}
		for _, c := range brctest.Canaries {
			if strings.Contains(line, strings.ToUpper(c)) {
				t.Errorf("metadata %q in %s", c, raw[i])
			}
		}
	}
	return out
}

// watched returns an app whose log starts after prepare, so that no other request can explain a VIN.
func watched(t *testing.T, prepare func(http.Handler, *store.Store)) (http.Handler, *bytes.Buffer) {
	t.Helper()
	h, db := app(t)
	prepare(h, db)
	var buf bytes.Buffer
	return AccessLog(slog.New(slog.NewJSONHandler(&buf, nil)), h), &buf
}

// follow opens the page that a request leads to, with the cookies that it set.
func follow(t *testing.T, h http.Handler, req *http.Request) (*httptest.ResponseRecorder, *http.Cookie) {
	t.Helper()
	w := check(t, h, req, http.StatusSeeOther)
	c := cookieOf(t, w, cookieName)
	check(t, h, visit(w.Header().Get("Location"), c), http.StatusOK)
	return w, c
}

func vins(t *testing.T, buf *bytes.Buffer, want ...string) {
	t.Helper()
	if got := onlySessionVIN(t, buf); !slices.Equal(got, want) {
		t.Errorf("vin of the requests: %q\nwant %q", got, want)
	}
	buf.Reset()
}

// The drop finds the vehicle, but only a request with the session that it opened logs the VIN.
func TestDropLogsVINOnlyInItsSession(t *testing.T) {
	for name, src := range map[string]string{"batch": zipped(threeTrips(t)...), "one recording": zipped(native(t).BRC()),
		"without an archive": native(t).BRC()} {
		t.Run(name, func(t *testing.T) {
			h, log := watched(t, func(http.Handler, *store.Store) {})
			w, c := follow(t, h, dropped(t, src))
			check(t, h, visit(w.Header().Get("Location"), c), http.StatusOK)
			vins(t, log, "", testVIN, testVIN)
			again := check(t, h, dropped(t, src, c), http.StatusSeeOther).Header().Get("Location")
			check(t, h, visit(again, c), http.StatusOK)
			vins(t, log, testVIN, testVIN)
			follow(t, h, dropped(t, src))
			vins(t, log, "", testVIN)
			h.ServeHTTP(httptest.NewRecorder(), visit(again, &http.Cookie{Name: cookieName, Value: "x"}))
			vins(t, log, "")
		})
	}
}

func TestPasswordResumptionLogsVINOnlyAfterwards(t *testing.T) {
	for _, src := range []string{zipped(threeTrips(t)...), zipped(native(t).BRC())} {
		h, log := watched(t, func(h http.Handler, db *store.Store) {
			enroll(t, h, testVIN, setupCode(t, db, testVIN), password, http.StatusSeeOther)
		})
		c, id := parked(t, h, src)
		check(t, h, claim(c, id, secret(wrong)), http.StatusUnauthorized)
		vins(t, log, "", "", "")
		follow(t, h, claim(c, id, secret(password)))
		vins(t, log, "", testVIN)
		c, id = parked(t, h, zipped(tripAt(t, testVIN, 5).BRC(), atRest(t, 9)))
		_, session := follow(t, h, claim(c, id, secret(password)))
		id = importID.FindStringSubmatch(page(t, h, session, reviewPath))[1]
		check(t, h, visit(listed(t, h, leave(session, id, "", "2")), session), http.StatusOK)
		vins(t, log, "", "", "", testVIN, testVIN, testVIN, testVIN)
	}
}

// A rejected file adds no VIN. An open vehicle keeps logging its own.
func TestRejectedUploadLogsNoVINOfTheFile(t *testing.T) {
	t.Parallel()
	good := native(t).BRC()
	for name, c := range map[string]struct {
		src    string
		status int
		drop   string // logged for a drop while the other vehicle is open
	}{
		"mixed":         {zipped(good, tripAt(t, siblingVIN, 1).BRC()), http.StatusUnprocessableEntity, ""},
		"missing":       {zipped(good, tripAt(t, "", 1).BRC()), http.StatusUnprocessableEntity, ""},
		"unverifiable":  {zipped(good, "canary"), http.StatusUnprocessableEntity, ""},
		"contradictory": {zipped(good) + zipped(good), http.StatusUnprocessableEntity, ""},
		"conflicting":   {zipped(good, tripAt(t, testVIN, 1).BRC()), http.StatusConflict, siblingVIN},
	} {
		t.Run(name, func(t *testing.T) {
			var open *http.Cookie
			h, log := watched(t, func(h http.Handler, _ *store.Store) { open = login(t, h, siblingVIN) })
			if c.status != http.StatusConflict {
				check(t, h, dropped(t, c.src), c.status)
				vins(t, log, "")
			}
			for _, req := range everyUpload(t, open, c.src) {
				check(t, h, req, c.status)
			}
			vins(t, log, c.drop, siblingVIN, siblingVIN, siblingVIN, siblingVIN)
		})
	}
}
