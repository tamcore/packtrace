// Package server provides the single-owner HTTP application.
package server

import (
	"database/sql"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/report"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

type appServer struct {
	db       *store.Store
	page     *template.Template
	secure   bool
	argon    chan struct{}
	profiles battery.Registry
	waiting  *waiting
	notices  *notices

	line             *line     // waits for an Argon2id slot
	uploads          *line     // has a slot for the work on an upload
	passwords, codes *throttle // attempts to use them
	logins, invites  *throttle // attempts to sign in, and to use the code of an account
	own              *throttle // attempts with the present password of an account

	accounts     bool // adds the routes of accounts and accepts their sessions
	onlyAccounts bool // a VIN opens nothing, and the sessions of vehicles are ignored
}

// New serves the app. secure marks cookies Secure for deployments behind a TLS terminator.
func New(db *store.Store, secure bool) http.Handler { return handler(db, secure, battery.Shipped) }

func newApp(db *store.Store, secure bool, profiles battery.Registry) appServer {
	return appServer{db, ui.New(), secure, make(chan struct{}, argonSlots), profiles, newWaiting(),
		&notices{items: map[string]notice{}}, passwordLine(), uploadLine(),
		newThrottle(), newThrottle(), newThrottle(), newThrottle(), newThrottle(), false, false}
}

func handler(db *store.Store, secure bool, profiles battery.Registry) http.Handler {
	return newApp(db, secure, profiles).routes()
}

// pages has every route of the access setting.
func (a appServer) pages() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("GET /{$}", a.home)
	m.HandleFunc("GET /static/app.css", ui.CSS)
	m.HandleFunc("GET /static/theme.js", ui.Script)
	m.HandleFunc("GET /static/drop.js", ui.DropScript)
	m.HandleFunc("GET /static/password.js", ui.PasswordScript)
	m.HandleFunc("GET /static/paste.js", ui.PasteScript)
	m.HandleFunc("POST /drop", a.drop)
	m.HandleFunc("GET /import", a.review)
	m.HandleFunc("POST /import", a.decide)
	m.HandleFunc("GET /reports/{id}", a.show)
	m.HandleFunc("GET /reports/{id}/pdf", a.show)
	m.HandleFunc("GET /reports/{id}/latest", a.show)
	m.HandleFunc("GET /reports/{id}/latest/pdf", a.show)
	m.HandleFunc("POST /reports/{id}/intervals", a.confirm)
	m.HandleFunc("POST /reports/{id}/name", a.rename)
	m.HandleFunc("POST /reports/{id}/dashboard", a.dashboard)
	a.testRoutes(m)
	a.trendRoutes(m)
	if a.onlyAccounts {
		a.publicRoutes(m)
	} else {
		a.vinRoutes(m)
	}
	if a.accounts {
		a.accountRoutes(m)
	}
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	m.HandleFunc("GET /readyz", a.ready)
	return m
}

func (a appServer) routes() http.Handler {
	handler := a.traced(a.gated(http.NewCrossOriginProtection().Handler(a.pages())))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy",
			"default-src 'none'; script-src 'self'; style-src 'self'; form-action 'self'; frame-ancestors 'none'")
		handler.ServeHTTP(w, r)
	})
}

func (a appServer) home(w http.ResponseWriter, r *http.Request) {
	if who, ok := a.account(r); ok {
		a.mine(w, r, who, "", http.StatusOK)
		return
	}
	v, ok := a.vehicle(r)
	if !ok {
		a.intro(w, r, "", 200)
		return
	}
	a.history(w, r, v, "", 200)
}

func (a appServer) history(w http.ResponseWriter, r *http.Request, v store.Vehicle, msg string, status int) {
	list, err := a.db.List(r.Context(), v)
	if err != nil {
		fail(w, r, storeReports, "History unavailable", err)
		return
	}
	hash := ""
	if v.Owner == "" { // the password of the VIN says nothing about the vehicle of an account
		if hash, err = a.db.Credential(r.Context(), v); err != nil {
			fail(w, r, storeCredential, "History unavailable", err)
			return
		}
	}
	next, err := a.choice(r.Context(), v)
	if err != nil {
		fail(w, r, storePreference, "History unavailable", err)
		return
	}
	tests, err := a.db.Tests(r.Context(), v)
	if err != nil {
		fail(w, r, storeTests, "History unavailable", err)
		return
	}
	slices.Reverse(tests)
	p, waits := a.waiting.get(binding(r))
	page := pageOf(r, v)
	page.History, page.Tests, page.Error = list, tests, msg
	page.Protected, page.Next, page.Waits = hash != "", next, waits && p.vehicle == v.Key
	page.Variants, page.Batch = a.profiles.Current().Variants, a.notices.of(r)
	if msg != "" && strings.HasSuffix(r.URL.Path, "/reports") {
		page.Refused = ui.Refused{Name: r.PostForm.Get("name"), Profile: r.PostForm.Get("profile")}
	}
	a.render(w, r, page, status)
}

const limit = 16 << 20

const expiredMessage = "The original inputs were removed. Recalculation is disabled. The saved report remains."

// loadFailed answers a failed report load and reports whether it did.
func loadFailed(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, sql.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, store.ErrExpired):
		http.Error(w, expiredMessage, http.StatusGone)
	default:
		fail(w, r, storeReport, notOpened, err)
	}
	return true
}

func readFiles(r *http.Request) ([]string, error) {
	var files []string
	for _, field := range []string{"start", "end"} {
		items := r.MultipartForm.File[field]
		if field == "end" && len(items) == 0 {
			break
		}
		if len(items) != 1 {
			return nil, errors.New("expected one file per input")
		}
		f, err := items[0].Open()
		if err != nil {
			return nil, err
		}
		var b strings.Builder
		b.Grow(int(items[0].Size))
		_, err = io.Copy(&b, f)
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		files = append(files, b.String())
	}
	r.MultipartForm = nil // it holds a second copy of the files
	return files, nil
}

// uploaded checks the size and binding of the upload form of an open vehicle.
func (a appServer) uploaded(w http.ResponseWriter, r *http.Request, v store.Vehicle) bool {
	msg, status := parseUpload(w, r)
	if status == 0 && r.PostForm.Get("binding") != binding(r) {
		msg, status = "Another vehicle was opened in this browser. Nothing was saved. Check the VIN, then repeat the "+
			"upload.", http.StatusConflict
	}
	switch status {
	case 0:
		return true
	case http.StatusRequestTimeout:
		a.cutOff(w, r, msg, status)
	default:
		a.history(w, r, v, msg, status)
	}
	return false
}

// parseUpload returns the message and status of a failure, or 0.
func parseUpload(w http.ResponseWriter, r *http.Request) (string, int) {
	err := paced(w, r, func() error { return r.ParseMultipartForm(limit) })
	switch {
	case err == nil:
		return "", 0
	case errors.Is(err, os.ErrDeadlineExceeded):
		return "The upload took too long. Nothing was saved. Send the file again over a faster connection.",
			http.StatusRequestTimeout
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return "The upload is larger than 16 MiB. Nothing was saved. Select a smaller file.",
			http.StatusRequestEntityTooLarge
	}
	return "The upload is incomplete. Nothing was saved. Select the file again.", http.StatusBadRequest
}

func (a appServer) create(w http.ResponseWriter, r *http.Request) {
	v, status := a.subject(r)
	switch status {
	case http.StatusUnauthorized:
		a.intro(w, r, "Open the vehicle again, then repeat the upload. Nothing was saved.", status)
		return
	case http.StatusNotFound:
		http.NotFound(w, r)
		return
	}
	if !a.enter(w, r, member, func() { a.history(w, r, v, tooManyUploads, http.StatusServiceUnavailable) }) {
		return
	}
	defer a.uploads.leave(member)
	if !a.uploaded(w, r, v) {
		return
	}
	name, err := report.Name(r.PostForm.Get("name"))
	if err != nil {
		a.history(w, r, v, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	files, err := readFiles(r)
	if err != nil {
		a.history(w, r, v, "Select one file per field. Nothing was saved.", http.StatusBadRequest)
		return
	}
	p, err := a.load(files)
	if err != nil {
		a.history(w, r, v, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	p.name = name
	a.join(w, r, v, p, r.PostForm.Get("profile"))
}

func (a appServer) show(w http.ResponseWriter, r *http.Request) {
	v, status := a.subject(r)
	if status != 0 {
		http.NotFound(w, r)
		return
	}
	a.showReport(w, r, v, "")
}

// showReport answers the owner, or an admin with the place of the report.
func (a appServer) showReport(w http.ResponseWriter, r *http.Request, v store.Vehicle, place string) {
	latest := strings.Contains(r.URL.Path, "/latest")
	e, raw, err := a.db.Get(r.Context(), v, r.PathValue("id"), latest)
	if loadFailed(w, r, err) {
		return
	}
	if latest {
		if e, err = a.recalculate(e, raw); err != nil {
			recalculationFailed(w, err)
			return
		}
	}
	e, notice, err := a.follow(r, v, e)
	if broke(w, r, notOpened, err) {
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if !strings.HasSuffix(r.URL.Path, "/pdf") {
		page := foreign(a.view(r, v, e, latest), place)
		page.Notice = notice
		a.render(w, r, page, 200)
		return
	}
	sanitized := r.URL.Query().Get("sanitized") == "1"
	data, err := report.PDF(e, sanitized)
	if err != nil {
		fail(w, r, pdfWrite, "Could not generate PDF", err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+fileName(e.ID, latest, sanitized)+`"`)
	_, _ = w.Write(data)
}

// fileName tells the copies of a report apart. The sanitized name must not identify the report.
func fileName(id string, latest, sanitized bool) string {
	analysis := "saved"
	if latest {
		analysis = "recalculated"
	}
	if sanitized {
		return "packtrace-sanitized-" + analysis + ".pdf"
	}
	return "packtrace-private-" + analysis + "-" + id + ".pdf"
}

func (a appServer) ready(w http.ResponseWriter, r *http.Request) {
	if err := a.db.Ready(r.Context()); err != nil {
		slog.Warn("not ready", "error", err)
		http.Error(w, "not ready", http.StatusServiceUnavailable)
		return
	}
	_, _ = io.WriteString(w, "ok\n")
}
