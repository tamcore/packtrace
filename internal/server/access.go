package server

import (
	"net/http"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

// Access selects who can open reports.
type Access string

const (
	ByVIN     Access = "vin"      // a VIN and its password open a history
	ByBoth    Access = "both"     // for the time of the change to accounts
	ByAccount Access = "accounts" // a VIN opens nothing
)

// AccessFor returns the setting with this name.
func AccessFor(name string) (Access, bool) {
	a := Access(name)
	return a, a == ByVIN || a == ByBoth || a == ByAccount
}

// NewFor serves the app with an access setting. New has the setting ByVIN.
func NewFor(access Access, db *store.Store, secure bool) http.Handler {
	return appFor(access, db, secure).routes()
}

func appFor(access Access, db *store.Store, secure bool) appServer {
	a := newApp(db, secure, battery.Shipped)
	a.accounts, a.onlyAccounts = access != ByVIN, access == ByAccount
	return a
}

// publicRoutes are for a visitor without an account.
func (a appServer) publicRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /upload", a.publish)
	m.HandleFunc("GET /upload", a.askPublic)
	m.HandleFunc("POST /upload/answer", a.answerPublic)
	m.HandleFunc("GET /r/{link}", a.linked)
	m.HandleFunc("GET /r/{link}/pdf", a.linked)
	m.HandleFunc("GET /r/{link}/latest", a.recalculated)
	m.HandleFunc("GET /r/{link}/latest/pdf", a.recalculated)
}

// vinRoutes open a VIN history or need the open vehicle of a session. They do not exist if only accounts have access.
func (a appServer) vinRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /open", a.open)
	m.HandleFunc("POST /close", a.close)
	m.HandleFunc("POST /enroll", a.enroll)
	m.HandleFunc("POST /password", a.password)
	m.HandleFunc("POST /profile", a.prefer)
	m.HandleFunc("POST /reports", a.create)
	m.HandleFunc("GET /drop", a.ask)
	m.HandleFunc("POST /drop/open", a.reply)
	m.HandleFunc("GET /trend", a.trend)
	m.HandleFunc("GET /tests/new", a.newTest)
	m.HandleFunc("POST /tests", a.addTest)
}
