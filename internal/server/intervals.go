package server

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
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
		return e, internalError{err, storeConfirmed}
	}
	e = marked(e, list)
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

const noInterval = "none"

// shown identifies the interval of a report by its bounds. Its index can name another interval in another analysis.
func shown(e store.Entry) string {
	switch {
	case !e.CSV:
		return ""
	case len(e.Intervals) == 0 || e.Selected < 0:
		return noInterval
	}
	return bounded(e.Intervals[e.Selected])
}

func bounded(iv battery.Interval) string {
	exact := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	return exact(iv.From) + "-" + exact(iv.To)
}

// follow applies the interval parameter. A link from the other analysis has the bounds of its interval in was
// instead. If this analysis cannot show that interval, follow keeps its default and returns a notice.
func (a appServer) follow(r *http.Request, v store.Vehicle, e store.Entry) (store.Entry, string, error) {
	q, was := r.URL.Query().Get("interval"), r.URL.Query().Get("was")
	if q == "" && was != "" {
		n := slices.IndexFunc(e.Intervals, func(iv battery.Interval) bool { return bounded(iv) == was })
		if n >= 0 {
			same, err := a.prepare(r, v, e, strconv.Itoa(n))
			if _, internal := errors.AsType[internalError](err); err == nil || internal {
				return same, "", err
			}
		}
	}
	e, err := a.prepare(r, v, e, q)
	if err != nil || q != "" || shown(e) == was {
		return e, "", err
	}
	return e, moved(was, shown(e)), nil
}

// edited is the address of a saved report after an edit. The form sends the shown interval in was.
func edited(id string, form url.Values) string {
	was := form.Get("was")
	if was == "" {
		return "/reports/" + id
	}
	return "/reports/" + id + "?was=" + url.QueryEscape(was)
}

// moved tells the user that the interval changed. A malformed text gives no notice.
func moved(was, now string) string {
	before, after := spanOf(was), spanOf(now)
	switch {
	case before == "" || after == "":
		return ""
	case before == after:
		return "The bounds of the interval " + after + " differ by less than one second between the two analyses."
	}
	return "The other analysis shows " + before + ". This one shows " + after + "."
}

func spanOf(s string) string {
	if s == noInterval {
		return "no interval"
	}
	from, to, _ := strings.Cut(s, "-")
	a, errFrom := strconv.ParseFloat(from, 64)
	b, errTo := strconv.ParseFloat(to, 64)
	if errFrom != nil || errTo != nil || !(a >= 0 && a < b && b < math.MaxInt32) {
		return ""
	}
	return battery.Interval{From: a, To: b}.Span()
}

// marked flags the intervals that a user confirmed under the algorithm of e.
func marked(e store.Entry, list []store.Bounds) store.Entry {
	ivs := slices.Clone(e.Intervals)
	for i, iv := range ivs {
		ivs[i].Confirmed = slices.Contains(list, store.Bounds{Algorithm: e.Algorithm, From: iv.From, To: iv.To})
	}
	e.Intervals = ivs
	return e
}

// posted checks the session and binding of a report form and loads the report it names.
func (a appServer) posted(w http.ResponseWriter, r *http.Request) (store.Vehicle, store.Entry, bool) {
	v, ok := a.bound(w, r)
	if !ok {
		return v, store.Entry{}, false
	}
	latest := r.PostForm.Get("latest") == "true"
	e, raw, err := a.db.Get(r.Context(), v, r.PathValue("id"), latest)
	if loadFailed(w, r, err) {
		return v, e, false
	}
	if latest {
		if e, err = a.recalculate(e, raw); err != nil {
			recalculationFailed(w, err)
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
	err = a.db.Confirm(r.Context(), session(r), v, time.Now(), id,
		store.Bounds{Algorithm: e.Algorithm, From: iv.From, To: iv.To})
	if writeFailed(w, r, storeConfirmation, err, "Could not save confirmation") {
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
