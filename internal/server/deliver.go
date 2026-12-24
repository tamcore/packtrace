package server

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const (
	otherSession = "Your session ended or changed after this page was opened. Nothing was saved. Check if you are " +
		"signed in, then select the file again."
	otherCar = "This recording belongs to another vehicle than this one. Nothing was saved. Upload it on My reports, " +
		"where its VIN selects the vehicle."
)

// deliver imports recordings into the vehicle of the account that their VIN names. Without a VIN, it asks for the
// vehicle.
func (a appServer) deliver(w http.ResponseWriter, r *http.Request, who store.Account, p pending, id identity) {
	if !id.known {
		a.hold(w, r, store.Vehicle{Owner: who.ID}, p)
		return
	}
	a.place(w, r, who, id.owner, p)
}

// place imports an upload into the vehicle of the account for the VIN of car. It adds this vehicle only if a report is
// possible.
func (a appServer) place(w http.ResponseWriter, r *http.Request, who store.Account, car store.Vehicle, p pending) {
	v, err := a.db.VehicleByVIN(r.Context(), who.ID, car)
	if errors.Is(err, sql.ErrNoRows) {
		v, err = store.Vehicle{Owner: who.ID}, nil // it has no remembered profile
	}
	if err != nil {
		fail(w, r, storeVehicles, notSaved, err)
		return
	}
	p, err = a.evaluate(r, v, p, "")
	if broke(w, r, notSaved, err) {
		return
	}
	if err != nil {
		a.intro(w, r, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	v, err = a.db.AddVehicle(r.Context(), session(r), who.ID, car, time.Now())
	if writeFailed(w, r, storeAddVehicle, err, notSaved) {
		return
	}
	a.finish(w, r, v, p)
}

// contradicts reports that a recording names another vehicle than v.
func (a appServer) contradicts(r *http.Request, v store.Vehicle, id identity) (bool, error) {
	if !id.known {
		return false, nil
	}
	if v.Owner == "" {
		return id.owner.Key != v.Key, nil
	}
	named, err := a.db.VehicleByVIN(r.Context(), v.Owner, id.owner)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return named.Key != v.Key, err
}
