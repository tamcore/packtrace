package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"runtime"
	"slices"
	"strconv"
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
	storeSignIn       cause = "store: sign in to an account"
	storeAccount      cause = "store: read an account"
	storeUsername     cause = "store: change a username"
	storeAccounts     cause = "store: list accounts"
	storeManage       cause = "store: change an account for an admin"
	storeEndSession   cause = "store: end a session"
	storeEnroll       cause = "store: set a password with a code"
	storePassword     cause = "store: change the password"
	storePasskeys     cause = "store: read the passkeys of an account"
	storePasskeyWrite cause = "store: add or revoke a passkey"
	storeImport       cause = "store: save reports"
	storeReport       cause = "store: read a report"
	storeReports      cause = "store: list reports"
	storeTrend        cause = "store: read the trend"
	storeAll          cause = "store: list the reports of all accounts"
	storeMove         cause = "store: assign or delete entries"
	storeVehicles     cause = "store: list the vehicles of an account"
	storeAddVehicle   cause = "store: add a vehicle"
	storeName         cause = "store: rename a report"
	storeRemoval      cause = "store: delete a report or a vehicle"
	storeCapture      cause = "store: save a capture date"
	storeConfirmation cause = "store: confirm an interval"
	storeConfirmed    cause = "store: read the confirmed intervals"
	storeReadings     cause = "store: save dashboard readings"
	storeDashboard    cause = "store: read dashboard readings"
	storePreference   cause = "store: read or save the preferred profile"
	storeTest         cause = "store: read a battery test"
	storeTests        cause = "store: list battery tests"
	storeTestWrite    cause = "store: save or delete a battery test"
	parseMatches      cause = "parse: compare the profiles of an upload"
	pdfWrite          cause = "pdf: write a report"
	templateRender    cause = "template: render a page"
	overloadPassword  cause = overload + "wait for a password check"
	overloadPasskeys  cause = overload + "passkeys that wait for a device"
	passkeyOptions    cause = "passkey: write or read the data of a passkey"
	overloadHeld      cause = overload + "uploads that wait for a decision"
	overloadUpload    cause = overload + "work on other uploads"
	timeoutPassword   cause = "timeout: wait for a password check"
	crashed           cause = "panic"
	notRecorded       cause = "not recorded"
)

const (
	notOpened = "Could not open report"
	notSaved  = "Could not save report. Nothing was saved."
	noSpace   = "This server has no space left for new reports. Nothing was saved. Try the same step again after the " +
		"operator made space."
)

// statusClientClosed is only in the log. The client ended the request, so nobody gets an answer.
const statusClientClosed = 499

// trace holds what the log needs to explain a request.
type trace struct {
	id                        string
	causes                    []string
	canceled, crashed, failed bool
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
func note(ctx context.Context, op cause, class string) {
	text := string(op)
	if class != "" {
		text += " (" + class + ")"
	}
	t := traceOf(ctx)
	t.causes = append(t.causes, text)
}

// internalError is a failure of the server in a function that also reports mistakes of the user.
type internalError struct {
	error
	op cause
}

// broke answers an internalError and reports whether err is one.
func broke(w http.ResponseWriter, r *http.Request, msg string, err error) bool {
	e, ok := errors.AsType[internalError](err)
	if ok {
		fail(w, r, e.op, msg, e.error)
	}
	return ok
}

// clientLeft reports that err exists only because the client ended its request, which is no server error. An expired
// deadline is one. Both databases return the error of the context if it stopped a statement.
func clientLeft(ctx context.Context, err error) bool {
	return errors.Is(err, context.Canceled) && errors.Is(ctx.Err(), context.Canceled)
}

// fail answers an unexpected error. Only the log gets the cause. The page has the ID to find it there.
func fail(w http.ResponseWriter, r *http.Request, op cause, msg string, err error) {
	traceOf(r.Context()).failed = true
	if clientLeft(r.Context(), err) {
		traceOf(r.Context()).canceled = true
	} else {
		note(r.Context(), op, errorClass(err))
	}
	status := http.StatusInternalServerError
	switch {
	case store.IsBusy(err):
		status = http.StatusServiceUnavailable
	case errors.Is(err, store.ErrNoSpace):
		msg, status = noSpace, http.StatusInsufficientStorage
	}
	refer(w, r, msg, status)
}

func refer(w http.ResponseWriter, r *http.Request, msg string, status int) {
	http.Error(w, msg+"\n\nReference for the operator of this server: "+traceOf(r.Context()).id, status)
}

func errorClass(err error) string {
	if e, ok := errors.AsType[template.ExecError](err); ok {
		return e.Name // of the template
	}
	return store.ErrorClass(err)
}

func (a appServer) render(w http.ResponseWriter, r *http.Request, v ui.View, status int) {
	v.HasPasskeys = a.keys != nil
	if g := gateOf(r); g != nil {
		v.User = g.user // so that every page of a session shows it
	}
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
		slog.String("path", loggable(r.URL.Path)),
		slog.Int("status", status),
		slog.String("cause", cmp.Or(strings.Join(t.causes, "; "), string(notRecorded))),
	)
}

// guard runs next. It answers a panic with an error page, or reports that the connection must end. The text of a panic
// can contain input, so the log gets only its type and its place.
func guard(w *recorder, r *http.Request, next http.Handler) (abort bool) {
	defer func() {
		switch v := recover(); v {
		case nil:
		case http.ErrAbortHandler:
			abort = true
		default:
			note(r.Context(), crashed, fmt.Sprintf("%T at %s", v, panicPlace()))
			traceOf(r.Context()).crashed = true
			if w.status != 0 {
				abort = true
				return
			}
			w.Header().Del("Content-Disposition")
			refer(w, r, "Something went wrong", http.StatusInternalServerError)
		}
	}()
	next.ServeHTTP(w, r)
	return false
}

// panicPlace returns the innermost function of Packtrace that panicked. Call it while the panic runs.
func panicPlace() string {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(0, pcs)])
	for panicked := false; ; {
		f, more := frames.Next()
		if _, name, ok := strings.Cut(f.Function, "/packtrace/"); ok && panicked {
			return name + ":" + strconv.Itoa(f.Line)
		}
		panicked = panicked || f.Function == "runtime.gopanic"
		if !more {
			return "unknown"
		}
	}
}
