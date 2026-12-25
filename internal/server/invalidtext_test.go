package server

import (
	"bytes"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

// PostgreSQL refuses these bytes in a text. SQLite accepts them.
var invalidText = map[string]string{"NUL": "\x00", "invalid UTF-8": "\xff"}

// createReport and the drop are the routes of webWrites with a file.
const createReport = "POST /reports"

type prepared func(*testing.T, http.Handler, *store.Store) *http.Request

// answered returns the status of an answer. It fails if the answer is an error of the server.
func answered(t *testing.T, h http.Handler, r *http.Request, what string) int {
	t.Helper()
	var log bytes.Buffer
	w := httptest.NewRecorder()
	AccessLog(slog.New(slog.NewJSONHandler(&log, nil)), h).ServeHTTP(w, r)
	if w.Code >= http.StatusInternalServerError || strings.Contains(log.String(), serverError) {
		t.Errorf("%s: status %d\n%s", what, w.Code, log.String())
	}
	return w.Code
}

func TestUnknownIDOfATestIsNotFound(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := entered(t, h, c, minimal())
	id := strings.TrimPrefix(path, testsPath+"/")
	for pattern := range routes(t) {
		method, route, _ := strings.Cut(pattern, " ")
		if !strings.HasPrefix(route, "/tests/{id}") {
			continue
		}
		for _, bad := range []string{"\x00", "\xff", id + "\x00", id + "0", id[1:], strings.Repeat("a", 2000),
			strings.ToUpper(id), " ", "x"} {
			for _, form := range []url.Values{revised(matchingForm(), "1"), revised(url.Values{}, "1")} {
				r := confirmForm(c, strings.Replace(route, "{id}", url.PathEscape(bad), 1), form)
				r.Method = method
				if status := answered(t, h, r, pattern); status != http.StatusNotFound {
					t.Errorf("%s with %.60q: status %d", pattern, bad, status)
				}
			}
		}
	}
	check(t, h, visit(path, c), http.StatusOK)
}

// forms has a valid request for every route that reads a form without files.
func forms() map[string]prepared {
	out := map[string]prepared{
		"sign-in": func(*testing.T, http.Handler, *store.Store) *http.Request { return signInReq(loginA, password) },
		"code": func(t *testing.T, _ http.Handler, db *store.Store) *http.Request {
			_, code, err := db.AddAccount(t.Context(), chief(t, db).acting(t, db), loginA, store.RoleUser, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			return codeReq(loginA, code, nextPassword)
		},
		publicUpload: func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
			c, id := askedPublic(t, h, otherModel(t))
			return publicAnswer(c, id, saveAction, defaultProfile)
		},
		"vehicle of an upload": placed,
	}
	for name, prepare := range webWrites {
		if route, _, _ := strings.Cut(name, "#"); route != createReport && route != "POST "+dropPath {
			out[name] = prepare
		}
	}
	return out
}

func TestInvalidTextInAFormIsNoServerError(t *testing.T) {
	t.Parallel()
	for name, prepare := range forms() {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			db, err := openStore(t, dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			h := newGarage(t, db)
			r := prepare(t, h, db)
			body, failed := io.ReadAll(r.Body)
			form, err := url.ParseQuery(string(body))
			if failed != nil || err != nil || len(form) == 0 {
				t.Fatal(form, failed, err)
			}
			for field, values := range form {
				for how, bad := range invalidText {
					for _, value := range []string{bad, values[0] + bad, "a" + bad + "b"} {
						changed := maps.Clone(form)
						changed[field] = []string{value}
						again := r.Clone(t.Context())
						again.Body = io.NopCloser(strings.NewReader(changed.Encode()))
						answered(t, h, again, field+" with "+how)
					}
				}
			}
			wantValidText(t, dir)
		})
	}
}

// wantValidText finds what SQLite stores without a complaint. The files of a report can have every byte.
func wantValidText(t *testing.T, dir string) {
	t.Helper()
	db, _ := direct(t, dir)
	all := contents(t, dir)
	delete(all, "reports")
	delete(all, "accounts")
	all["texts of accounts"] = rowsOf(t, db, "(SELECT login,role,hash FROM accounts) a")
	all["texts of reports"] = rowsOf(t, db, "(SELECT name,engine,profile FROM reports) r")
	for table, rows := range all {
		for _, row := range rows {
			if strings.Contains(row, `\x00`) || strings.Contains(row, `\xff`) {
				t.Errorf("%s stores invalid text: %.200s", table, row)
			}
		}
	}
}

func TestInvalidTextBesideAFileIsNoServerError(t *testing.T) {
	dir := t.TempDir()
	db, err := openStore(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	h := newGarage(t, db)
	c := login(t, h, testVIN)
	for how, bad := range invalidText {
		answered(t, h, uploadNamed(t, c, tripName+bad, fixture(t, startFile)), "a name with "+how)
		for _, field := range []string{fieldProfile, "binding"} {
			r := uploadForm(t, c, map[string]string{field: tripName + bad}, fixture(t, startFile))
			answered(t, h, r, field+" with "+how)
		}
	}
	wantValidText(t, dir)
}

func TestInvalidTextInAnAddressIsNoServerError(t *testing.T) {
	h, _ := app(t)
	c := login(t, h, testVIN)
	path := imported(t, h, c, fixture(t, startFile))
	for how, bad := range invalidText {
		bad = url.QueryEscape(bad)
		for _, address := range []string{"/reports/" + bad, "/reports/" + bad + "/latest/pdf", path + "?interval=" + bad,
			path + "?was=" + bad, path + "?batch=" + bad, trendPath + "?report=" + bad, trendPath + "?axis=" + bad,
			"/?batch=" + bad} {
			answered(t, h, visit(address, c), address+" with "+how)
		}
	}
}
