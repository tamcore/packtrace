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

	form := url.Values{"vin": {"TEST0000000000001"}}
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
	if open["route"] != "POST /open" || open["status"] != float64(http.StatusSeeOther) ||
		open["vin"] != "TEST0000000000001" {
		t.Fatalf("open line: %v", open)
	}
	if show["route"] != "GET /reports/{id}" || show["vehicle"] == nil || show["vin"] != nil {
		t.Fatalf("show line: %v", show)
	}
	for _, leak := range []string{"abc123", "secret", cookie.Value} {
		if strings.Contains(buf.String(), leak) {
			t.Fatalf("log leaks %q: %s", leak, buf.String())
		}
	}
	if miss["route"] != "unmatched" || miss["status"] != float64(http.StatusNotFound) {
		t.Fatalf("unmatched line: %v", miss)
	}
	for _, k := range []string{"method", "bytes", "duration_ms"} {
		if _, ok := open[k]; !ok {
			t.Fatalf("missing %s in %v", k, open)
		}
	}
}
