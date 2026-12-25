package server

import (
	"net/http"
	"slices"
	"time"

	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// adminRoutes are only for an admin. Each handler starts with admin, and answers with refuseAdmin if that fails.
func (a appServer) adminRoutes(m *http.ServeMux) {
	a.filedRoutes(m)
	a.moveRoutes(m)
	m.HandleFunc("GET /admin/accounts", a.listAccounts)
	m.HandleFunc("POST /admin/accounts", a.addAccount)
	m.HandleFunc("GET /admin/accounts/{id}", a.showAccount)
	m.HandleFunc("POST /admin/accounts/{id}/code", a.issueCode)
	m.HandleFunc("POST /admin/accounts/{id}/username", a.renameAccount)
	m.HandleFunc("POST /admin/accounts/{id}/role", a.changeRole)
	m.HandleFunc("GET /admin/accounts/{id}/delete", a.askDeletion)
	m.HandleFunc("POST /admin/accounts/{id}/delete", a.deleteAccount)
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
	a.accountList(w, r, ui.View{Page: ui.PageAccounts}, http.StatusOK)
}

// accountList completes the page with all accounts and with the one in the address.
func (a appServer) accountList(w http.ResponseWriter, r *http.Request, page ui.View, status int) {
	list, err := a.db.Accounts(r.Context(), time.Now())
	if err != nil {
		fail(w, r, storeAccounts, "Accounts unavailable", err)
		return
	}
	page.Binding, page.Accounts = binding(r), list
	if r.Method == http.MethodGet {
		page.Saved = accountSaved[r.URL.Query().Get("saved")]
	}
	if id := r.PathValue("id"); id != "" {
		i := slices.IndexFunc(list, func(e store.AccountEntry) bool { return e.ID == id })
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		page.Managed = &list[i]
	}
	a.render(w, r, page, status)
}
