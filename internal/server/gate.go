package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

type gateKey struct{}

// sessionGate checks the session of an answer again before its first byte. An ended session never becomes live again.
// If it is live now, it was also live while the handler read the data of the vehicle, so one lookup covers all reads.
type sessionGate struct {
	http.ResponseWriter
	r             *http.Request
	check         func() error // nil while the request uses no session
	lost          error        // the session lookup failed, so nobody knows if a vehicle is open
	started, shut bool
	user          store.Account // of an account session
	accounts      bool          // the server has accounts
	onlyAccounts  bool
}

func gateOf(r *http.Request) *sessionGate {
	g, _ := r.Context().Value(gateKey{}).(*sessionGate)
	return g
}

// lose keeps the error of a session lookup, so that the answer does not pretend that no session is open.
func lose(r *http.Request, err error) {
	if g := gateOf(r); g != nil && !errors.Is(err, sql.ErrNoRows) {
		g.lost = err
	}
}

const signInAgain = "Sign in again"

// ended tells how to get a new session.
func ended(r *http.Request) string {
	g := gateOf(r)
	switch {
	case g != nil && (g.onlyAccounts || g.user.ID != ""):
		return signInAgain
	case g != nil && g.accounts && g.check == nil: // nobody knows the kind of the earlier session
		return "Sign in or open the vehicle again"
	}
	return "Open the vehicle again"
}

func (g *sessionGate) WriteHeader(status int) {
	if g.started {
		if !g.shut {
			g.ResponseWriter.WriteHeader(status)
		}
		return
	}
	g.started = true
	err := g.lost
	// A redirect carries no data and follows a write that can end the session itself, such as a password change.
	if err == nil && g.check != nil && status/100 != 3 {
		err = g.check()
	}
	if err == nil {
		g.ResponseWriter.WriteHeader(status)
		return
	}
	g.shut = true
	g.Header().Del("Content-Disposition")
	g.Header().Del("Location")
	if errors.Is(err, sql.ErrNoRows) {
		err = store.ErrDenied
	}
	writeFailed(g.ResponseWriter, g.r, storeSession, err, "Could not check the session")
}

func (g *sessionGate) Write(b []byte) (int, error) {
	if !g.started {
		g.WriteHeader(http.StatusOK)
	}
	if g.shut {
		return len(b), nil
	}
	return g.ResponseWriter.Write(b)
}

// SetReadDeadline passes the limit for a slow upload to the connection.
func (g *sessionGate) SetReadDeadline(t time.Time) error {
	return http.NewResponseController(g.ResponseWriter).SetReadDeadline(t)
}

func (a appServer) gated(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g := &sessionGate{ResponseWriter: w, accounts: a.accounts, onlyAccounts: a.onlyAccounts}
		g.r = r.WithContext(context.WithValue(r.Context(), gateKey{}, g))
		next.ServeHTTP(g, g.r)
	})
}

// unread answers a request that would act without a vehicle although its session lookup failed. All other handlers
// only write an answer then, which the gate replaces.
func unread(w http.ResponseWriter, r *http.Request) bool {
	g := gateOf(r)
	if g == nil || g.lost == nil {
		return false
	}
	w.WriteHeader(http.StatusInternalServerError)
	return true
}

// uses ties the answer of r to a session.
func (a appServer) uses(r *http.Request, token string) {
	if g := gateOf(r); g != nil {
		g.check = func() error {
			_, err := a.db.SessionEnd(r.Context(), token, time.Now())
			return err
		}
	}
}
