package server

import (
	"net/http"
	"time"

	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// adminRoutes are only for an admin. Each handler starts with admin, and answers with refuseAdmin if that fails.
func (a appServer) adminRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /admin/accounts", a.listAccounts)
}

// admin returns the account of the session if it is an admin now. It calls account, so a request must call only one of
// them. The end of the role also ends the session, so the gate covers the rest of the request.
func (a appServer) admin(r *http.Request) (store.Account, bool) {
	who, ok := a.account(r)
	return who, ok && who.Role == store.RoleAdmin
}

// refuseAdmin answers a user like an address that does not exist.
func refuseAdmin(w http.ResponseWriter, r *http.Request) {
	if g := gateOf(r); g == nil || g.user.ID == "" {
		http.Error(w, signInAgain, http.StatusUnauthorized)
		return
	}
	http.NotFound(w, r)
}

func (a appServer) listAccounts(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.admin(r); !ok {
		refuseAdmin(w, r)
		return
	}
	a.accountList(w, r, "", http.StatusOK)
}

func (a appServer) accountList(w http.ResponseWriter, r *http.Request, msg string, status int) {
	list, err := a.db.Accounts(r.Context(), time.Now())
	if err != nil {
		fail(w, r, storeAccounts, "Accounts unavailable", err)
		return
	}
	a.render(w, r, ui.View{Page: ui.PageAccounts, Binding: binding(r), Error: msg, Accounts: list}, status)
}
