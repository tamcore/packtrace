package server

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

// choose marks confirmed intervals and applies the interval query parameter.
func (a appServer) choose(r *http.Request, v store.Vehicle, e store.Entry, q string) (store.Entry, error) {
	if len(e.Intervals) == 0 {
		return e, nil
	}
	list, err := a.db.Confirmed(r.Context(), v, e.ID)
	if err != nil {
		return e, errors.New("could not load confirmations")
	}
	ivs := slices.Clone(e.Intervals)
	for i, iv := range ivs {
		ivs[i].Confirmed = slices.Contains(list, store.Bounds{Algorithm: e.Algorithm, From: iv.From, To: iv.To})
	}
	e.Intervals = ivs
	if q == "" {
		return e, nil
	}
	n, err := strconv.Atoi(q)
	if err != nil {
		return e, errors.New("invalid interval")
	}
	e.Report, err = e.Select(n)
	return e, err
}

// posted checks the session and binding of a report form and loads the report it names.
func (a appServer) posted(w http.ResponseWriter, r *http.Request) (store.Vehicle, store.Entry, bool) {
	v, ok := a.vehicle(r)
	if !ok {
		http.Error(w, "Open the vehicle again", http.StatusUnauthorized)
		return v, store.Entry{}, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if r.ParseForm() != nil {
		http.Error(w, "Invalid request", 400)
		return v, store.Entry{}, false
	}
	if r.PostForm.Get("binding") != binding(r) {
		http.Error(w, "Vehicle changed. Refresh first.", http.StatusConflict)
		return v, store.Entry{}, false
	}
	latest := r.PostForm.Get("latest") == "true"
	e, raw, err := a.db.Get(r.Context(), v, r.PathValue("id"), latest)
	if loadFailed(w, r, err) {
		return v, e, false
	}
	if latest {
		if e.Report, err = battery.Analyze(raw); err != nil {
			http.Error(w, "Could not open report", 500)
			return v, e, false
		}
	}
	return v, e, true
}

// back redirects to the report page the form came from.
func back(w http.ResponseWriter, r *http.Request, id string, interval int) {
	path := "/reports/" + id
	if r.PostForm.Get("latest") == "true" {
		path += "/latest"
	}
	if interval >= 0 {
		path += "?interval=" + strconv.Itoa(interval)
	}
	http.Redirect(w, r, path, http.StatusSeeOther)
}

func (a appServer) confirm(w http.ResponseWriter, r *http.Request) {
	v, e, ok := a.posted(w, r)
	if !ok {
		return
	}
	id := e.ID
	n, err := strconv.Atoi(r.PostForm.Get("interval"))
	if err != nil || n < 0 || n >= len(e.Intervals) || e.Intervals[n].Status != battery.Ambiguous {
		http.Error(w, "Only ambiguous intervals need confirmation", 400)
		return
	}
	iv := e.Intervals[n]
	if stale(r.PostForm, e.Algorithm, iv) {
		http.Error(w, "The report changed. Reload and confirm again.", http.StatusConflict)
		return
	}
	if err = a.db.Confirm(r.Context(), v, id, store.Bounds{Algorithm: e.Algorithm, From: iv.From, To: iv.To},
		time.Now()); err != nil {
		http.Error(w, "Could not save confirmation", 500)
		return
	}
	back(w, r, id, n)
}

// stale reports whether the confirmed form shows other rules or bounds than the recomputed interval.
func stale(form url.Values, algorithm string, iv battery.Interval) bool {
	from, errFrom := strconv.ParseFloat(form.Get("from"), 64)
	to, errTo := strconv.ParseFloat(form.Get("to"), 64)
	return errFrom != nil || errTo != nil || form.Get("algorithm") != algorithm || from != iv.From || to != iv.To
}
