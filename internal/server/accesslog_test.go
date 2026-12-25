package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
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

func TestAccessLogRecordsRouteAndStatus(t *testing.T) {
	var buf bytes.Buffer
	h, _ := app(t)
	cookie := login(t, h, testVIN)
	h = AccessLog(slog.New(slog.NewJSONHandler(&buf, nil)), h)
	h.ServeHTTP(httptest.NewRecorder(), visit("/reports/abc123?x=secret", cookie))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/nope", nil))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/healthz", nil))

	lines := logged(t, &buf)
	if len(lines) != 2 {
		t.Fatalf("want 2 access lines without probes, got %d: %s", len(lines), buf.String())
	}
	show, miss := lines[0], lines[1]
	if show["path"] != "/reports/abc123" || show["status"] != float64(http.StatusNotFound) || show["username"] == nil {
		t.Fatalf("show line: %v", show)
	}
	for _, leak := range []string{"secret", cookie.Value, testVIN} {
		if strings.Contains(buf.String(), leak) {
			t.Fatalf("log leaks %q: %s", leak, buf.String())
		}
	}
	if miss["path"] != "/nope" || miss["status"] != float64(http.StatusNotFound) {
		t.Fatalf("unmatched line: %v", miss)
	}
	for _, k := range []string{"method", "bytes", "duration_ms"} {
		if _, ok := show[k]; !ok {
			t.Fatalf("missing %s in %v", k, show)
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

// noVIN checks the unchanged log lines for a VIN and for other metadata of a recording or an archive.
func noVIN(t *testing.T, log string) {
	t.Helper()
	lacks(t, strings.ToUpper(log), testVIN, siblingVIN, `"VIN"`)
	noCanary(t, "the log", log)
}

func TestUploadsLogNoVIN(t *testing.T) {
	t.Parallel()
	good := native(t).BRC()
	for name, src := range map[string]string{"one": good, "zipped": zipped(good),
		"batch": zipped(threeTrips(t)...), "question": otherModel(t), "nameless": nativeFor(t, "").BRC(),
		"mixed": mixed(t), "unverifiable": zipped(good, "canary"), "contradictory": zipped(good) + zipped(good),
		"other vehicle": nativeFor(t, siblingVIN).BRC()} {
		t.Run(name, func(t *testing.T) {
			h, _ := app(t)
			var log bytes.Buffer
			c := login(t, h, testVIN)
			h = AccessLog(slog.New(slog.NewJSONHandler(&log, nil)), h)
			for _, req := range append(everyUpload(t, c, src), public(t, src)) {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if to := w.Header().Get("Location"); to != "" {
					h.ServeHTTP(httptest.NewRecorder(), visit(to, c))
				}
			}
			noVIN(t, log.String())
		})
	}
}
