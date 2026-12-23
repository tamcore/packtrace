package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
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
	cookie := rec.Result().Cookies()[0]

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
