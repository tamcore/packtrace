// Package server provides the single-owner HTTP application.
package server

import (
	"database/sql"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/report"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

type appServer struct {
	db       *store.Store
	page     *template.Template
	limit    *throttle
	secure   bool
	argon    chan struct{}
	profiles battery.Registry
	waiting  *waiting
}

// New serves the app. secure marks cookies Secure for deployments behind a TLS terminator.
func New(db *store.Store, secure bool) http.Handler { return handler(db, secure, battery.Shipped) }

func newApp(db *store.Store, secure bool, profiles battery.Registry) appServer {
	return appServer{db, ui.New(), &throttle{fails: map[string]window{}}, secure, make(chan struct{}, argonSlots),
		profiles, newWaiting()}
}

func handler(db *store.Store, secure bool, profiles battery.Registry) http.Handler {
	return newApp(db, secure, profiles).routes()
}

func (a appServer) routes() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /{$}", a.home)
	m.HandleFunc("GET /static/app.css", ui.CSS)
	m.HandleFunc("GET /static/theme.js", ui.Script)
	m.HandleFunc("GET /static/drop.js", ui.DropScript)
	m.HandleFunc("POST /reports", a.create)
	m.HandleFunc("POST /drop", a.drop)
	m.HandleFunc("GET /drop", a.ask)
	m.HandleFunc("POST /drop/open", a.reply)
	m.HandleFunc("GET /import", a.review)
	m.HandleFunc("POST /import", a.decide)
	m.HandleFunc("GET /reports/{id}", a.show)
	m.HandleFunc("GET /reports/{id}/pdf", a.show)
	m.HandleFunc("GET /reports/{id}/latest", a.show)
	m.HandleFunc("GET /reports/{id}/latest/pdf", a.show)
	m.HandleFunc("POST /reports/{id}/intervals", a.confirm)
	m.HandleFunc("POST /reports/{id}/name", a.rename)
	m.HandleFunc("POST /reports/{id}/dashboard", a.dashboard)
	m.HandleFunc("POST /open", a.open)
	m.HandleFunc("POST /close", a.close)
	m.HandleFunc("POST /enroll", a.enroll)
	m.HandleFunc("POST /password", a.password)
	m.HandleFunc("POST /profile", a.prefer)
	a.testRoutes(m)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	m.HandleFunc("GET /readyz", a.ready)
	handler := http.NewCrossOriginProtection().Handler(m)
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
	v, ok := a.vehicle(r)
	if !ok {
		a.intro(w, "", 200)
		return
	}
	a.history(w, r, v, "", 200)
}

func (a appServer) history(w http.ResponseWriter, r *http.Request, v store.Vehicle, msg string, status int) {
	list, err := a.db.List(r.Context(), v)
	if err != nil {
		http.Error(w, "History unavailable", 500)
		return
	}
	hash, err := a.db.Credential(r.Context(), v)
	if err != nil {
		http.Error(w, "History unavailable", 500)
		return
	}
	next, err := a.choice(r.Context(), v)
	if err != nil {
		http.Error(w, "History unavailable", 500)
		return
	}
	tests, err := a.db.Tests(r.Context(), v)
	if err != nil {
		http.Error(w, "History unavailable", 500)
		return
	}
	slices.Reverse(tests)
	_, waits := a.waiting.get(binding(r))
	ui.Render(w, a.page, ui.View{Suffix: v.Suffix, Binding: binding(r), History: list, Error: msg,
		Protected: hash != "", Next: next, Waits: waits, Variants: a.profiles.Current().Variants,
		Tests: tests}, status)
}

const limit = 16 << 20

const expiredMessage = "The original inputs were removed. Recalculation is disabled. The original report remains."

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
		http.Error(w, "Could not open report", 500)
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
		b, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		files = append(files, string(b))
	}
	return files, nil
}

// uploaded checks the session, size and binding of an upload form.
func (a appServer) uploaded(w http.ResponseWriter, r *http.Request) (store.Vehicle, bool) {
	v, ok := a.vehicle(r)
	if !ok {
		http.Error(w, "Open the vehicle again", http.StatusUnauthorized)
		return v, false
	}
	return v, parseUpload(w, r) && sameSession(w, r)
}

func parseUpload(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseMultipartForm(limit); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			http.Error(w, "Upload exceeds 16 MiB", http.StatusRequestEntityTooLarge)
			return false
		}
		http.Error(w, "Invalid multipart upload", 400)
		return false
	}
	return true
}

func (a appServer) create(w http.ResponseWriter, r *http.Request) {
	v, ok := a.uploaded(w, r)
	if !ok {
		return
	}
	name, err := report.Name(r.PostForm.Get("name"))
	if err != nil {
		a.history(w, r, v, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	files, err := readFiles(r)
	if err != nil {
		http.Error(w, "Select one export per input.", 400)
		return
	}
	match, err := a.profiles.Match(files)
	if err != nil {
		a.history(w, r, v, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	a.join(w, r, v, pending{name: name, files: files, match: match}, r.PostForm.Get("profile"))
}

func (a appServer) save(w http.ResponseWriter, r *http.Request, v store.Vehicle, p pending, result battery.Report,
	profile battery.Profile) {
	session := ""
	if c, err := r.Cookie(cookieName); err == nil {
		session = c.Value
	}
	id, err := a.db.Import(r.Context(), session, v, time.Now(), result, profile, p.files, p.name)
	if errors.Is(err, store.ErrDenied) {
		http.Error(w, "Open the vehicle again", http.StatusUnauthorized)
		return
	}
	if err != nil {
		http.Error(w, "Could not save report", 500)
		return
	}
	http.Redirect(w, r, "/reports/"+id, http.StatusSeeOther)
}

func (a appServer) show(w http.ResponseWriter, r *http.Request) {
	v, ok := a.vehicle(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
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
	if e, err = a.prepare(r, v, e, r.URL.Query().Get("interval")); err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if !strings.HasSuffix(r.URL.Path, "/pdf") {
		ui.Render(w, a.page, a.view(r, v, e, latest), 200)
		return
	}
	data, err := report.PDF(e, r.URL.Query().Get("sanitized") == "1")
	if err != nil {
		http.Error(w, "Could not generate PDF", 500)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="packtrace-`+e.ID+`.pdf"`)
	_, _ = w.Write(data)
}

func (a appServer) ready(w http.ResponseWriter, r *http.Request) {
	if err := a.db.Ready(r.Context()); err != nil {
		slog.Warn("not ready", "error", err)
		http.Error(w, "not ready", http.StatusServiceUnavailable)
		return
	}
	_, _ = io.WriteString(w, "ok\n")
}
