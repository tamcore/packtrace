package server

import (
	"net/http"
	"slices"
	"strconv"

	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// mine shows the reports and battery tests of all vehicles of the account, or of the one in the query. A page with a
// message always starts with the newest entries of all vehicles.
func (a appServer) mine(w http.ResponseWriter, r *http.Request, who store.Account, msg string, status int) {
	cars, err := a.db.Vehicles(r.Context(), who.ID)
	if err != nil {
		fail(w, r, storeVehicles, "Vehicles unavailable", err)
		return
	}
	list, ok := ui.Listing{Path: "/", Number: 1}, true
	if msg == "" {
		list.Vehicle = r.URL.Query().Get("vehicle")
		list.Number, ok = pageNumber(r)
	}
	known := slices.ContainsFunc(cars, func(v store.Vehicle) bool { return v.Key == list.Vehicle })
	if !ok || list.Vehicle != "" && !known {
		http.NotFound(w, r)
		return
	}
	if list.Items, list.Total, err = a.db.Mine(r.Context(), who.ID, list.Vehicle, list.Number); err != nil {
		fail(w, r, storeReports, "History unavailable", err)
		return
	}
	if list.Number > list.Last() {
		http.NotFound(w, r)
		return
	}
	_, waits := a.waiting.get(binding(r))
	a.render(w, r, ui.View{Binding: binding(r), Vehicles: cars, Listing: list, Waits: waits, Error: msg}, status)
}

// pageNumber returns the page in the query, or 1 without one.
func pageNumber(r *http.Request) (int, bool) {
	text := r.URL.Query().Get("page")
	if text == "" {
		return 1, true
	}
	n, err := strconv.ParseInt(text, 10, 32)
	return int(n), err == nil && n > 0
}
