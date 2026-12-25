package store_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/server"
	"github.com/tamcore/packtrace/internal/store"
)

const testVIN = "TEST0000000000001"

var bindingField = regexp.MustCompile(`name="binding" value="([^"]+)"`)

// form returns a request with the session and its binding. A file makes it an upload.
func form(t *testing.T, path, binding, name, file string, session *http.Cookie) *http.Request {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	kind := w.FormDataContentType()
	if file == "" {
		body.WriteString(url.Values{"binding": {binding}, "name": {name}}.Encode())
		kind = "application/x-www-form-urlencoded"
	} else {
		part, err := w.CreateFormFile("start", "scan.txt")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(part, file)
		_ = w.WriteField("binding", binding)
		_ = w.WriteField("name", name)
		_ = w.Close()
	}
	r := httptest.NewRequest("POST", path, &body)
	r.Header.Set("Content-Type", kind)
	r.AddCookie(session)
	return r
}

// signedIn returns the ID of the first admin and the token of its session.
func signedIn(t *testing.T, db *store.Store) (string, string) {
	t.Helper()
	const login = "chief"
	if err := db.CreateFirstAdmin(t.Context(), login, "synthetic passphrase", time.Now()); err != nil {
		t.Fatal(err)
	}
	who, hash, err := db.AccountCredential(t.Context(), login)
	if err != nil {
		t.Fatal(err)
	}
	token, err := db.SignIn(t.Context(), who, hash, false, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return who.ID, token
}

// The client leaves after the last statement of a write, so database/sql rolls the transaction back.
func TestClientThatLeavesBeforeTheCommitIsNoServerError(t *testing.T) {
	db, err := store.OpenBackend(t, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	scan, err := os.ReadFile("../../testdata/snapshot.txt")
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	h := server.AccessLog(slog.New(slog.NewJSONHandler(&log, nil)), server.New(db, false))
	send := func(r *http.Request) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	who, token := signedIn(t, db)
	session := &http.Cookie{Name: "packtrace_vehicle", Value: token}
	car, _ := store.VehicleFor(testVIN)
	v, err := db.AddVehicle(t.Context(), token, who, car, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	upload := "/vehicles/" + v.Key + "/reports"
	home := httptest.NewRequest("GET", "/", nil)
	home.AddCookie(session)
	binding := bindingField.FindStringSubmatch(send(home).Body.String())[1]
	report := send(form(t, upload, binding, "Before", string(scan), session)).Header().Get("Location")

	for name, r := range map[string]*http.Request{
		"rename": form(t, report+"/name", binding, "After", "", session),
		"import": form(t, upload, binding, "After", string(scan), session),
	} {
		ctx, cancel := context.WithCancel(t.Context())
		store.EndBeforeCommit(t, cancel)
		log.Reset()
		send(r.WithContext(ctx))
		if ctx.Err() == nil {
			t.Fatal(name, "wrote nothing")
		}
		if lines := log.String(); strings.Count(lines, "\n") != 1 || !strings.Contains(lines, `"msg":"request"`) ||
			!strings.Contains(lines, `"status":499`) || strings.Contains(lines, "server error") {
			t.Errorf("%s: %s", name, lines)
		}
	}
	if list, err := db.List(t.Context(), v); err != nil || len(list) != 1 || list[0].Name != "Before" {
		t.Error("a request of a client that left changed data", list, err)
	}
}
