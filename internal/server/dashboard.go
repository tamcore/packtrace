package server

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// prepare applies the interval selection and any stored dashboard readings of that selection.
func (a appServer) prepare(r *http.Request, v store.Vehicle, e store.Entry, q string) (store.Entry, error) {
	e, err := a.choose(r, v, e, q)
	if err != nil || e.Start == nil || e.Energy == "" {
		return e, err
	}
	d, err := a.db.Dashboard(r.Context(), v, e.ID, selection(e))
	if err != nil {
		return e, internalError{err, storeDashboard}
	}
	if d != nil {
		e.Report, err = e.WithDashboard(*d, e.Profile)
	}
	return e, err
}

// selection identifies the shown figures. Snapshot pairs use zero bounds.
func selection(e store.Entry) store.Bounds {
	if len(e.Intervals) == 0 || e.Selected < 0 {
		return store.Bounds{}
	}
	iv := e.Intervals[e.Selected]
	return store.Bounds{Algorithm: e.Algorithm, From: iv.From, To: iv.To}
}

func (a appServer) view(r *http.Request, v store.Vehicle, e store.Entry, latest bool) ui.View {
	_, err := a.profiles.Reusable(e.Profile)
	page := pageOf(r, v)
	page.Entry, page.Latest, page.Fixed, page.Shown = &e, latest, err != nil, shown(e)
	page.Batch, page.Vehicle = a.notices.of(r), a.profiles.Describe(e.Profile)
	page.Link, page.Public = r.PathValue("link"), v.Public()
	return page
}

func readings(form url.Values) (battery.Dashboard, error) {
	start, errStart := strconv.ParseFloat(form.Get("start"), 64)
	end, errEnd := strconv.ParseFloat(form.Get("end"), 64)
	return battery.Dashboard{Start: start, End: end}, errors.Join(errStart, errEnd)
}

// dashboard stores manual readings beside the report. The original analysis stays untouched.
func (a appServer) dashboard(w http.ResponseWriter, r *http.Request) {
	v, e, ok := a.posted(w, r)
	if !ok {
		return
	}
	q, n := r.PostForm.Get("interval"), -1
	if len(e.Intervals) > 0 && q == "" {
		http.Error(w, "Select an interval first", 400)
		return
	}
	e, err := a.choose(r, v, e, q)
	if broke(w, r, notOpened, err) {
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	if len(e.Intervals) > 0 {
		if n = e.Selected; stale(r.PostForm, e.Algorithm, e.Intervals[n]) {
			http.Error(w, "The report changed. Reload and enter the readings again.", http.StatusConflict)
			return
		}
	}
	d, err := readings(r.PostForm)
	res, applyErr := e.WithDashboard(d, e.Profile)
	if err != nil || applyErr != nil {
		http.Error(w, "Enter both dashboard readings between 0 and 100 %.", 400)
		return
	}
	if res.Manual.Reason != "" {
		http.Error(w, "Dashboard readings rejected: "+res.Manual.Reason+".", http.StatusUnprocessableEntity)
		return
	}
	err = a.db.SetDashboard(r.Context(), session(r), v, time.Now(), e.ID, selection(e), d)
	if writeFailed(w, r, storeReadings, err, "Could not save dashboard readings") {
		return
	}
	back(w, r, e.ID, n)
}
