package server

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

const (
	accountsPath = "/admin/accounts"
	savedRole    = "role"
	savedDeleted = "deleted"
	ownInstead   = "This is your own account. Change its username and password on the page Account, with the present " +
		"password. Nothing changed."
	lastAdmin = "No other admin has set a password, so nobody could manage the accounts. Nothing changed."
)

var accountSaved = map[string]string{
	savedLogin:   "The username was changed. The sessions of the account stay.",
	savedRole:    "The role was changed. All sessions and the code of the account have ended.",
	savedDeleted: "The account was deleted. Its reports and battery tests stay without an owner.",
}

// administered checks the session of an admin, the size and the binding of a form.
func (a appServer) administered(w http.ResponseWriter, r *http.Request) (store.Account, bool) {
	who, ok := a.admin(r)
	if !ok {
		refuseAdmin(w, r)
		return who, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, formLimit)
	if r.ParseForm() != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return who, false
	}
	return who, sameSession(w, r)
}

func (a appServer) showAccount(w http.ResponseWriter, r *http.Request) {
	a.managed(w, r, ui.PageManage)
}

func (a appServer) askDeletion(w http.ResponseWriter, r *http.Request) {
	a.managed(w, r, ui.PageDelete)
}

func (a appServer) managed(w http.ResponseWriter, r *http.Request, page string) {
	if _, ok := a.admin(r); !ok {
		refuseAdmin(w, r)
		return
	}
	a.accountList(w, r, ui.View{Page: page}, http.StatusOK)
}

// addAccount shows the code in its answer, because nobody can read it later.
func (a appServer) addAccount(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.administered(w, r); !ok {
		return
	}
	page := ui.View{Page: ui.PageAccounts}
	role, ok := roleOf(r)
	if !ok {
		page.Error = "Select a role. Nothing changed."
		a.accountList(w, r, page, http.StatusBadRequest)
		return
	}
	who, code, err := a.db.AddAccount(r.Context(), session(r), r.PostForm.Get("login"), role, time.Now())
	if a.unmanaged(w, r, page, err) {
		return
	}
	page.Code = &ui.Code{Login: who.Login, Text: code}
	a.accountList(w, r, page, http.StatusOK)
}

func roleOf(r *http.Request) (string, bool) {
	role := r.PostForm.Get("role")
	return role, role == store.RoleAdmin || role == store.RoleUser
}

// unmanaged answers a failed change of an account and reports whether it did.
func (a appServer) unmanaged(w http.ResponseWriter, r *http.Request, page ui.View, err error) bool {
	msg, status := loginFailure(err)
	if errors.Is(err, store.ErrLastAdmin) {
		msg, status = lastAdmin, http.StatusConflict
	}
	switch {
	case status != 0:
		page.Error = msg
		a.accountList(w, r, page, status)
	case errors.Is(err, sql.ErrNoRows):
		http.NotFound(w, r)
	default:
		return writeFailed(w, r, storeManage, err, "Cannot change the account")
	}
	return true
}

// other returns true if the form is for another account than the one of the session. A stolen session of an admin must
// not replace the password of this admin without the present one.
func (a appServer) other(w http.ResponseWriter, r *http.Request) bool {
	who, ok := a.administered(w, r)
	if ok && who.ID == r.PathValue("id") {
		a.accountList(w, r, ui.View{Page: ui.PageManage, Error: ownInstead}, http.StatusConflict)
		return false
	}
	return ok
}

func (a appServer) issueCode(w http.ResponseWriter, r *http.Request) {
	if !a.other(w, r) {
		return
	}
	page := ui.View{Page: ui.PageManage}
	code, err := a.db.IssueAccountCode(r.Context(), session(r), r.PathValue("id"), time.Now())
	if a.unmanaged(w, r, page, err) {
		return
	}
	page.Code = &ui.Code{Text: code}
	a.accountList(w, r, page, http.StatusOK)
}

func (a appServer) renameAccount(w http.ResponseWriter, r *http.Request) {
	if !a.other(w, r) {
		return
	}
	id := r.PathValue("id")
	err := a.db.SetLogin(r.Context(), session(r), id, r.PostForm.Get("login"), time.Now())
	if !a.unmanaged(w, r, ui.View{Page: ui.PageManage}, err) {
		http.Redirect(w, r, accountsPath+"/"+id+"?saved="+savedLogin, http.StatusSeeOther)
	}
}

func (a appServer) changeRole(w http.ResponseWriter, r *http.Request) {
	who, ok := a.administered(w, r)
	if !ok {
		return
	}
	id, page := r.PathValue("id"), ui.View{Page: ui.PageManage}
	role, ok := roleOf(r)
	if !ok {
		page.Error = "Select a role. Nothing changed."
		a.accountList(w, r, page, http.StatusBadRequest)
		return
	}
	if a.unmanaged(w, r, page, a.db.SetRole(r.Context(), session(r), id, role, time.Now())) {
		return
	}
	if who.ID == id && role != store.RoleAdmin {
		a.leave(w, r)
		return
	}
	http.Redirect(w, r, accountsPath+"/"+id+"?saved="+savedRole, http.StatusSeeOther)
}

func (a appServer) deleteAccount(w http.ResponseWriter, r *http.Request) {
	who, ok := a.administered(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	err := a.db.DeleteAccount(r.Context(), session(r), id, time.Now())
	if a.unmanaged(w, r, ui.View{Page: ui.PageManage}, err) {
		return
	}
	if who.ID == id {
		a.leave(w, r)
		return
	}
	http.Redirect(w, r, accountsPath+"?saved="+savedDeleted, http.StatusSeeOther)
}
