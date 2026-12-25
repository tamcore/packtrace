package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// filedRoutes show the entries of all owners to an admin. They change nothing.
func (a appServer) filedRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /admin/reports", a.allReports)
	m.HandleFunc("GET /admin/reports/{id}", a.anyReport)
	m.HandleFunc("GET /admin/reports/{id}/pdf", a.anyReport)
	m.HandleFunc("GET /admin/reports/{id}/latest", a.anyReport)
	m.HandleFunc("GET /admin/reports/{id}/latest/pdf", a.anyReport)
	m.HandleFunc("GET /admin/tests/{id}", a.anyTest)
}

func (a appServer) allReports(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.admin(r); !ok {
		refuseAdmin(w, r)
		return
	}
	number, ok := pageNumber(r)
	list, name := ui.Listing{Path: r.URL.Path, Number: number, Admin: true}, ui.PageReports
	if r.URL.Query().Get("owner") == "none" {
		list.Unowned, name = true, ui.PageUnowned
	}
	var err, failed error
	list.Items, list.Total, err = a.db.AllEntries(r.Context(), list.Unowned, number)
	list.Logins, failed = a.db.Logins(r.Context())
	if err = errors.Join(err, failed); err != nil {
		fail(w, r, storeAll, "Reports unavailable", err)
		return
	}
	if !ok || number > list.Last() {
		http.NotFound(w, r)
		return
	}
	a.render(w, r, ui.View{Page: name, Listing: list}, http.StatusOK)
}

func (a appServer) anyReport(w http.ResponseWriter, r *http.Request) {
	if f, ok := a.found(w, r, a.db.ReportOf); ok {
		a.showReport(w, r, f.Vehicle, f.Place())
	}
}

func (a appServer) anyTest(w http.ResponseWriter, r *http.Request) {
	if f, ok := a.found(w, r, a.db.TestOf); ok {
		a.showEntry(w, r, f.Vehicle, f.Place())
	}
}

// found returns the entry in the address for an admin.
func (a appServer) found(w http.ResponseWriter, r *http.Request,
	find func(context.Context, string) (store.Filed, error)) (store.Filed, bool) {
	if _, ok := a.admin(r); !ok {
		refuseAdmin(w, r)
		return store.Filed{}, false
	}
	f, err := find(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		http.NotFound(w, r)
		return f, false
	case err != nil:
		fail(w, r, storeAll, notOpened, err)
		return f, false
	}
	if f.Vehicle.Suffix == "" {
		f.Vehicle.Suffix = unknownEnding
	}
	return f, true
}

// unknownEnding stands for the last characters of the VIN. A VIN history stores only a digest.
const unknownEnding = "····"

// foreign marks a page that shows an entry at its place to an admin.
func foreign(page ui.View, place string) ui.View {
	if place != "" {
		page.Admin, page.Label, page.Base, page.Name = true, place, "", ""
	}
	return page
}
