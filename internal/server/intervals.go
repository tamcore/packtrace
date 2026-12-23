package server

import (
	"database/sql"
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
func (a appServer) choose(r *http.Request, v store.Vehicle, e store.Entry) (store.Entry, error) {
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
	q := r.URL.Query().Get("interval")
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

func (a appServer) confirm(w http.ResponseWriter, r *http.Request) {
	v, ok := a.vehicle(r)
	if !ok {
		http.Error(w, "Open the vehicle again", http.StatusUnauthorized)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if r.ParseForm() != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	if r.PostForm.Get("binding") != binding(r) {
		http.Error(w, "Vehicle changed. Refresh first.", http.StatusConflict)
		return
	}
	id, latest := r.PathValue("id"), r.PostForm.Get("latest") == "true"
	e, raw, err := a.db.Get(r.Context(), v, id, latest)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err == nil && latest {
		e.Report, err = battery.Analyze(raw)
	}
	if err != nil {
		http.Error(w, "Could not open report", 500)
		return
	}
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
	path := "/reports/" + id
	if latest {
		path += "/latest"
	}
	http.Redirect(w, r, path+"?interval="+strconv.Itoa(n), http.StatusSeeOther)
}

// stale reports whether the confirmed form shows other rules or bounds than the recomputed interval.
func stale(form url.Values, algorithm string, iv battery.Interval) bool {
	from, errFrom := strconv.ParseFloat(form.Get("from"), 64)
	to, errTo := strconv.ParseFloat(form.Get("to"), 64)
	return errFrom != nil || errTo != nil || form.Get("algorithm") != algorithm || from != iv.From || to != iv.To
}
