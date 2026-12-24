package server

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

func TestCancelledRequestIsNoServerError(t *testing.T) {
	h, db := app(t)
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	session := login(t, h, siblingVIN)
	for name, req := range map[string]*http.Request{"page": visit("/", session), "form": openReq(testVIN, password)} {
		c := newClient(t, h)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		c.h.ServeHTTP(httptest.NewRecorder(), req.WithContext(ctx))
		if lines := logged(t, c.log); len(lines) != 1 || lines[0]["status"] != float64(statusClientClosed) {
			t.Error(name, lines)
		}
	}
}

// ending is a context that ends with a reason of the test at a moment of the test.
type ending struct {
	context.Context
	done   chan struct{}
	reason error
}

func (c *ending) Done() <-chan struct{} { return c.done }

func (c *ending) Err() error {
	select {
	case <-c.done:
		return c.reason
	default:
		return nil
	}
}

func TestEndOfTheWaitForAPasswordCheck(t *testing.T) {
	original := argonQueued
	t.Cleanup(func() { argonQueued = original })
	for reason, want := range map[error][]string{
		context.Canceled:         {"499 request"},
		context.DeadlineExceeded: {"503 " + serverError, "503 " + requestLine},
	} {
		_, db := app(t)
		a := newApp(db, false, battery.Shipped)
		for range argonSlots {
			a.argon <- struct{}{}
		}
		code := setupCode(t, db, testVIN)
		ctx := &ending{t.Context(), make(chan struct{}), reason}
		argonQueued = func() { close(ctx.done) }
		var buf bytes.Buffer
		h, w := AccessLog(slog.New(slog.NewJSONHandler(&buf, nil)), a.routes()), httptest.NewRecorder()
		h.ServeHTTP(w, enrollReq(testVIN, code, password).WithContext(ctx))
		lines := logged(t, &buf)
		got := make([]string, 0, len(lines))
		for _, m := range lines {
			got = append(got, fmt.Sprintf("%v %v", m["status"], m["msg"]))
			if m["msg"] == serverError && (m["cause"] != string(timeoutPassword) || m["level"] != levelError) {
				t.Error(m)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%v: %q, want %q", reason, got, want)
		}
		v, _ := store.VehicleFor(testVIN)
		if valid, err := db.SetupCodeValid(t.Context(), v, code, time.Now()); err != nil || !valid {
			t.Errorf("%v: the code is used: %v", reason, err)
		}
		if len(given(w)) != 0 {
			t.Errorf("%v: opened a session", reason)
		}
		if a.line.total != 0 || a.line.visitors != 0 {
			t.Errorf("%v: the request keeps its place in the line", reason)
		}
	}
}

// The end of the context stops a statement that SQLite already runs.
func TestInterruptedStatementKeepsItsReason(t *testing.T) {
	const endless = "WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM c) SELECT max(n) FROM c"
	for reason, want := range map[error]string{
		context.Canceled:         "[499 <nil>]",
		context.DeadlineExceeded: "[500 " + string(storeReports) + " (timeout) 500 <nil>]",
	} {
		db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "long.db"))
		if err != nil {
			t.Fatal(err)
		}
		ctx := &ending{t.Context(), make(chan struct{}), reason}
		time.AfterFunc(50*time.Millisecond, func() { close(ctx.done) })
		var buf bytes.Buffer
		h := AccessLog(slog.New(slog.NewJSONHandler(&buf, nil)), http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				var n int
				fail(w, r, storeReports, "", db.QueryRowContext(r.Context(), endless).Scan(&n))
			}))
		h.ServeHTTP(httptest.NewRecorder(), fetch("/").WithContext(ctx))
		lines := logged(t, &buf)
		got := make([]any, 0, 2*len(lines))
		for _, m := range lines {
			got = append(got, m["status"], m["cause"])
		}
		if fmt.Sprint(got) != want {
			t.Errorf("%v: %v, want %s", reason, got, want)
		}
		_ = db.Close()
	}
}
