package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// traceCookie keeps the ID that connects the log lines of one browser session. It gives access to nothing.
const traceCookie = "packtrace_trace"

// traceFormat is the format of rand.Text.
var traceFormat = regexp.MustCompile(`^[A-Z2-7]{26}$`)

type traceKey struct{}

// overload starts the causes that are no fault of the server.
const overload = "overload: "

// cause names the operation that failed. The log gets only these texts and the class of the error.
type cause string

const (
	storeSession      cause = "store: check the session"
	storeCredential   cause = "store: read the credential"
	storeUnlock       cause = "store: open a session"
	storeEndSession   cause = "store: end a session"
	storeEnroll       cause = "store: set a password with a code"
	storePassword     cause = "store: change the password"
	storeImport       cause = "store: save reports"
	storeReport       cause = "store: read a report"
	storeReports      cause = "store: list reports"
	storeTrend        cause = "store: read the trend"
	storeName         cause = "store: rename a report"
	storeCapture      cause = "store: save a capture date"
	storeConfirmation cause = "store: confirm an interval"
	storeReadings     cause = "store: save dashboard readings"
	storePreference   cause = "store: read or save the preferred profile"
	storeTest         cause = "store: read a battery test"
	storeTests        cause = "store: list battery tests"
	storeTestWrite    cause = "store: save or delete a battery test"
	parseMatches      cause = "parse: compare the profiles of an upload"
	pdfWrite          cause = "pdf: write a report"
	templateRender    cause = "template: render a page"
	overloadPassword  cause = overload + "wait for a password check"
	overloadParked    cause = overload + "uploads that wait for a vehicle"
	overloadHeld      cause = overload + "uploads that wait for a decision"
	notRecorded       cause = "not recorded"
)

// trace holds what the log needs to explain a request.
type trace struct {
	id     string
	causes []string
}

func traceOf(ctx context.Context) *trace {
	if t, ok := ctx.Value(traceKey{}).(*trace); ok {
		return t
	}
	return &trace{}
}

func isProbe(r *http.Request) bool { return r.URL.Path == "/healthz" || r.URL.Path == "/readyz" }

// traced gives each browser session its ID before any handler runs.
func (a appServer) traced(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isProbe(r) {
			next.ServeHTTP(w, r)
			return
		}
		t := traceOf(r.Context())
		if c, err := r.Cookie(traceCookie); err == nil && traceFormat.MatchString(c.Value) {
			t.id = c.Value
		} else {
			t.id = a.newTrace(w, r)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), traceKey{}, t)))
	})
}

func (a appServer) newTrace(w http.ResponseWriter, r *http.Request) string {
	id := rand.Text()
	a.setCookie(w, r, traceCookie, id, 0)
	return id
}

// note keeps the cause of a server error for the log.
func note(ctx context.Context, op cause, err error) {
	text := string(op)
	if err != nil {
		text += " (" + errorClass(err) + ")"
	}
	t := traceOf(ctx)
	t.causes = append(t.causes, text)
}

// fail answers an unexpected error. Only the log gets the cause. The page has the ID to find it there.
func fail(w http.ResponseWriter, r *http.Request, op cause, msg string, err error) {
	note(r.Context(), op, err)
	http.Error(w, msg+"\n\nReference for the operator of this server: "+traceOf(r.Context()).id, 500)
}

func errorClass(err error) string {
	if e, ok := errors.AsType[template.ExecError](err); ok {
		return e.Name // of the template
	}
	return store.ErrorClass(err)
}

func (a appServer) render(w http.ResponseWriter, r *http.Request, v ui.View, status int) {
	if err := ui.Render(w, a.page, v, status); err != nil {
		fail(w, r, templateRender, "Could not render the page", err)
	}
}

// logFailure writes one line for a response with a server error. It is only a warning if nothing but an overload
// caused it.
func logFailure(log *slog.Logger, r *http.Request, status int, t *trace) {
	level := slog.LevelWarn
	unexpected := func(s string) bool { return !strings.HasPrefix(s, overload) }
	if len(t.causes) == 0 || slices.ContainsFunc(t.causes, unexpected) {
		level = slog.LevelError
	}
	log.LogAttrs(r.Context(), level, "server error",
		slog.String("session", t.id),
		slog.String("method", r.Method),
		slog.String("path", r.URL.Path),
		slog.Int("status", status),
		slog.String("cause", cmp.Or(strings.Join(t.causes, "; "), string(notRecorded))),
	)
}
