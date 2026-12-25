package server

import (
	"bytes"
	"database/sql"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/battery"
)

const (
	lostSession    = "Could not check the session\n"
	tableConfirmed = "confirmations"
	requestLine    = "request"
)

// hide makes every statement on a table fail, on both databases.
func hide(t *testing.T, dir, table string) {
	t.Helper()
	db, _ := direct(t, dir)
	if _, err := db.ExecContext(t.Context(), "ALTER TABLE "+table+" RENAME TO hidden"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
}

// later runs f when a request logs its account, which is right after the session lookup.
func later(h http.Handler, f func()) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(&afterCheck{r.Context(), f}))
	})
}

// single returns the only error line of a request, which the page and the request line must match.
func single(t *testing.T, h http.Handler, req *http.Request, status int) (string, *httptest.ResponseRecorder) {
	t.Helper()
	c := newClient(t, h)
	w, lines := c.send(req, status)
	contains(t, w.Body.String(), c.id())
	return failed(t, c, w, lines, levelError), w
}

func TestFailedSessionLookupIsNoSignOut(t *testing.T) {
	t.Parallel()
	requests := accountWrites()
	for name, a := range accountAnswers() {
		requests["answer "+name] = a.prepare
	}
	for name, prepare := range requests {
		t.Run(name, func(t *testing.T) {
			h, dir, req := parkedCar(t, prepare)
			before := contents(t, dir)
			hide(t, dir, "account_sessions")
			cause, w := single(t, h, req, 500)
			if !strings.Contains(cause, string(storeSession)+" (") || !strings.HasPrefix(w.Body.String(), lostSession) &&
				!strings.HasPrefix(cause, string(storeEndSession)) {
				t.Errorf("%q for %q", cause, w.Body)
			}
			lacks(t, w.Body.String(), canaryName, canaryProvider, neighbourName)
			if w.Header().Get("Location") != "" {
				t.Error("leads to another page")
			}
			after := contents(t, dir)
			after["account_sessions"] = after["hidden"]
			delete(after, "hidden")
			if !reflect.DeepEqual(after, before) {
				t.Error("a request with an unknown session changed data")
			}
		})
	}
}

func TestClosedDatabaseIsNoSignOut(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	_ = db.Close()
	for _, req := range []*http.Request{visit("/", c), visit("/reports/unknown", c), visit(trendPath, c),
		dropped(t, native(t).BRC(), c)} {
		if cause, _ := single(t, h, req, 500); !strings.HasPrefix(cause, string(storeSession)) {
			t.Errorf("%s: %q", req.URL, cause)
		}
	}
	check(t, h, fetch("/"), 200)
	check(t, h, fetch("/reports/unknown"), 404)
}

// Each case reads one table after the session lookup.
func TestFailedReadIsNoMistakeOfTheUser(t *testing.T) {
	for name, c := range map[string]struct {
		table string
		op    cause
		req   func(*testing.T, http.Handler, *http.Cookie) *http.Request
	}{
		"chosen interval": {tableConfirmed, storeConfirmed,
			func(t *testing.T, h http.Handler, c *http.Cookie) *http.Request {
				return visit(imported(t, h, c, fixture(t, "midtrip.csv"))+"?interval=0", c)
			}},
		"interval of another analysis": {tableConfirmed, storeConfirmed,
			func(t *testing.T, h http.Handler, c *http.Cookie) *http.Request {
				e := imported(t, h, c, fixture(t, "midtrip.csv"))
				link, _, _ := strings.Cut(strings.SplitN(page(t, h, c, e), "/latest?was=", 2)[1], `"`)
				return visit(e+"/latest?was="+link, c)
			}},
		"readings": {"dashboards", storeDashboard, func(t *testing.T, h http.Handler, c *http.Cookie) *http.Request {
			w := check(t, h, upload(t, c, fixture(t, startFile), fixture(t, "end.txt")), 303)
			return visit(w.Header().Get("Location"), c)
		}},
		"remembered profile": {"profile_preferences", storePreference,
			func(t *testing.T, _ http.Handler, c *http.Cookie) *http.Request {
				return upload(t, c, fixture(t, "snapshot.txt"))
			}},
	} {
		for how, hides := range map[string]bool{"unreadable table": true, "closed database": false} {
			t.Run(name+"/"+how, func(t *testing.T) {
				dir := t.TempDir()
				db, err := openStore(t, dir)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Close() })
				var h http.Handler = newGarage(t, db)
				req := c.req(t, h, login(t, h, testVIN))
				if hides {
					hide(t, dir, c.table)
				} else {
					h = later(h, func() { _ = db.Close() })
				}
				got, w := single(t, h, req, 500)
				if hides && !strings.HasPrefix(got, string(c.op)+" (") {
					t.Errorf("cause %q", got)
				}
				lacks(t, w.Body.String(), "could not", "hidden")
			})
		}
	}
}

func TestUploadWithoutThePreferenceSavesNothing(t *testing.T) {
	h, db, dir := openApp(t)
	p := newcomer(t, db, loginA)
	hide(t, dir, "profile_preferences")
	for _, r := range []*http.Request{dropped(t, native(t).BRC(), p.cookie), public(t, native(t).BRC())} {
		if cause, _ := single(t, h, r, 500); !strings.HasPrefix(cause, string(storePreference)) {
			t.Error(cause)
		}
	}
	after := contents(t, dir)
	if len(after["vehicles"])+len(after["reports"]) != 0 {
		t.Error("added a vehicle or saved a report")
	}
}

func TestUnknownSessionStaysSignedOut(t *testing.T) {
	h, db := app(t)
	c := login(t, h, testVIN)
	if err := db.SignOut(t.Context(), c.Value); err != nil {
		t.Fatal(err)
	}
	for _, k := range []*http.Cookie{c, {Name: cookieName, Value: "x"}} {
		for path, status := range map[string]int{"/": 200, "/reports/x": 404, reviewPath: 401, accountPath: 303} {
			if _, lines := newClient(t, New(db, false)).send(visit(path, k), status); len(lines) != 1 {
				t.Error(path, lines)
			}
		}
	}
}

// crashing returns the lines and the answer of a real server, because only that one ends a connection.
func crashing(t *testing.T, f http.HandlerFunc) ([]map[string]any, *http.Response, error) {
	t.Helper()
	var lines, own bytes.Buffer
	srv := httptest.NewUnstartedServer(AccessLog(slog.New(slog.NewJSONHandler(&lines, nil)), f))
	srv.Config.ErrorLog = log.New(&own, "", 0)
	srv.Start()
	resp, err := srv.Client().Get(srv.URL + "/x?q=" + unlogged)
	var body []byte
	if err == nil {
		body, err = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
	}
	srv.Close()
	if own.Len() != 0 || strings.Contains(lines.String()+string(body), unlogged) {
		t.Errorf("text of the panic: %s%s%s", own.String(), lines.String(), body)
	}
	return logged(t, &lines), resp, err
}

func TestPanicBeforeTheFirstByte(t *testing.T) {
	for class, f := range map[string]func(){
		"string":                 func() { panic(unlogged) },
		"*errors.errorString":    func() { panic(io.ErrUnexpectedEOF) },
		"runtime.boundsError":    func() { _ = make([]int, 1)[len(unlogged)] },
		"*runtime.PanicNilError": func() { panic(nil) },
	} {
		lines, resp, err := crashing(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Disposition", "attachment")
			f()
		})
		if err != nil || resp.StatusCode != 500 || resp.Header.Get("Content-Disposition") != "" {
			t.Fatal(class, resp, err)
		}
		body, _ := io.ReadAll(resp.Body)
		contains(t, string(body), "Reference for the operator")
		if len(lines) != 2 || lines[0]["msg"] != serverError || lines[1]["msg"] != requestLine ||
			lines[0]["level"] != levelError || lines[1]["status"] != float64(500) {
			t.Fatal(class, lines)
		}
		if cause, _ := lines[0]["cause"].(string); !strings.HasPrefix(cause, string(crashed)+" ("+class+
			" at internal/server.") || !strings.Contains(cause, "TestPanicBeforeTheFirstByte") {
			t.Errorf("%s: %q", class, cause)
		}
	}
}

func TestPanicAfterTheFirstByteEndsTheConnection(t *testing.T) {
	lines, _, err := crashing(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "part")
		panic(unlogged)
	})
	if err == nil {
		t.Error("the client must see that the answer is incomplete")
	}
	if len(lines) != 2 || lines[0]["msg"] != serverError || lines[1]["msg"] != requestLine ||
		lines[0]["status"] != float64(200) || lines[0]["level"] != levelError {
		t.Error(lines)
	}
}

func TestAbortedAnswerIsNoError(t *testing.T) {
	lines, _, err := crashing(t, func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	if err == nil || len(lines) != 1 || lines[0]["msg"] != requestLine {
		t.Error(lines, err)
	}
}

func TestPanicInTheAppKeepsTheTrace(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	a.page = nil
	if cause, _ := single(t, a.routes(), fetch("/"), 500); !strings.HasPrefix(cause, string(crashed)) {
		t.Error(cause)
	}
}

func TestBusyStoreAsksForANewAttempt(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "busy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	first, _ := db.Conn(t.Context())
	second, _ := db.Conn(t.Context())
	if _, err = first.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	_, err = second.ExecContext(t.Context(), "BEGIN IMMEDIATE")
	_, own := app(t)
	h := newApp(own, false, battery.Shipped).traced(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fail(w, r, storeImport, notSaved, err)
	}))
	if cause, _ := single(t, h, fetch("/"), 503); cause != string(storeImport)+" (sqlite 5)" {
		t.Error(cause)
	}
	_ = first.Close()
	_ = second.Close()
}
