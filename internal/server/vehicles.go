package server

import (
	"cmp"
	"net/http"
	"strings"
	"time"

	"github.com/tamcore/packtrace/internal/report"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// vehicleRoutes are for an account session. Reports and tests keep their addresses, because subject finds the vehicle.
func (a appServer) vehicleRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /import/vehicle", a.settle)
	m.HandleFunc("GET /vehicles/{vehicle}", a.car)
	m.HandleFunc("POST /vehicles/{vehicle}/reports", a.create)
	m.HandleFunc("GET /vehicles/{vehicle}/trend", a.trend)
	m.HandleFunc("GET /vehicles/{vehicle}/tests/new", a.newTest)
	m.HandleFunc("POST /vehicles/{vehicle}/tests", a.addTest)
	m.HandleFunc("POST /vehicles/{vehicle}/profile", a.prefer)
	m.HandleFunc("POST /vehicles/{vehicle}/name", a.nameVehicle)
	a.removalRoutes(m)
}

// subject returns the vehicle of a request, or the status of its refusal. In a vehicle session it is the open vehicle.
// An account names a vehicle, a report or a test in the address, or its session has an upload that waits. The IDs of
// others are as unknown as a wrong ID.
func (a appServer) subject(r *http.Request) (store.Vehicle, int) {
	user, ok := a.account(r)
	if !ok {
		v, open := a.vehicle(r)
		switch {
		case !open:
			return store.Vehicle{}, http.StatusUnauthorized
		case r.PathValue("vehicle") != "":
			return store.Vehicle{}, http.StatusNotFound
		}
		return v, 0
	}
	v, err := a.addressed(r, user.ID)
	if err == nil {
		return v, 0
	}
	lose(r, err)
	return store.Vehicle{}, http.StatusNotFound
}

func (a appServer) addressed(r *http.Request, account string) (store.Vehicle, error) {
	id := r.PathValue("id")
	switch {
	case r.PathValue("vehicle") != "":
		return a.db.VehicleByID(r.Context(), account, r.PathValue("vehicle"))
	case r.URL.Path == reviewPath:
		p, _ := a.waiting.get(binding(r))
		return a.db.VehicleByID(r.Context(), account, p.vehicle)
	case strings.HasPrefix(r.URL.Path, "/tests/"):
		return a.db.VehicleOfTest(r.Context(), account, id)
	}
	return a.db.VehicleOfReport(r.Context(), account, id)
}

// absent answers an account whose request names no vehicle.
func (a appServer) absent(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != reviewPath {
		http.NotFound(w, r)
		return
	}
	switch p, ok := a.waiting.get(binding(r)); {
	case !ok || p.vehicle != "":
		a.intro(w, r, nothingWaits, http.StatusGone)
	case r.Method == http.MethodPost:
		a.which(w, r, p, noChoice, http.StatusUnprocessableEntity)
	default:
		a.which(w, r, p, "", http.StatusOK)
	}
}

// base starts the addresses of a vehicle of an account. It is empty for a vehicle session.
func base(v store.Vehicle) string {
	if v.Owner == "" {
		return ""
	}
	return "/vehicles/" + v.Key
}

// home is the address of the history of a vehicle.
func home(v store.Vehicle) string { return cmp.Or(base(v), "/") }

// pageOf starts a page of a vehicle.
func pageOf(r *http.Request, v store.Vehicle) ui.View {
	page := ui.View{Suffix: v.Suffix, Binding: binding(r), Base: base(v)}
	if v.Owner != "" {
		page.Label, page.Name = v.Label(), v.Name
	}
	return page
}

func (a appServer) car(w http.ResponseWriter, r *http.Request) {
	v, status := a.subject(r)
	if status != 0 {
		http.NotFound(w, r)
		return
	}
	a.history(w, r, v, "", http.StatusOK)
}

func (a appServer) nameVehicle(w http.ResponseWriter, r *http.Request) {
	v, ok := a.bound(w, r)
	if !ok {
		return
	}
	name, err := report.Name(r.PostForm.Get("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	err = a.db.NameVehicle(r.Context(), session(r), v, time.Now(), name)
	if writeFailed(w, r, storeName, err, "Could not rename the vehicle") {
		return
	}
	http.Redirect(w, r, home(v), http.StatusSeeOther)
}
