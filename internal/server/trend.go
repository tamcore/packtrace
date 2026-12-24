package server

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

// trendReports bounds the query and the page. Older imports stay in the history.
const trendReports = 200

func (a appServer) trendRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /reports/{id}/captured", a.correct)
}

func (a appServer) trend(w http.ResponseWriter, r *http.Request) {
	v, status := a.subject(r)
	if status == http.StatusUnauthorized {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if status != 0 {
		http.NotFound(w, r)
		return
	}
	past, total, err := a.db.Past(r.Context(), v, trendReports)
	samples, failed := a.samples(r.Context(), v, past)
	tests, unread := a.db.Tests(r.Context(), v)
	if err = errors.Join(err, failed, unread); err != nil {
		fail(w, r, storeTrend, "History unavailable", err)
		return
	}
	t := ui.NewTrend(battery.Trend(samples), r.URL.Query().Get("axis") == "odometer")
	t.Shown, t.Total = len(past), total
	rows := make([]battery.TestRow, len(tests))
	for i, e := range tests {
		rows[i] = battery.TestRow{ID: e.ID, IndependentTest: e.IndependentTest}
	}
	t.AddTests(rows)
	if id := r.URL.Query().Get("report"); id != "" && !t.Select(id) {
		http.NotFound(w, r)
		return
	}
	t.Move(base(v))
	page := pageOf(r, v)
	page.Trend = &t
	a.render(w, r, page, 200)
}

func (a appServer) samples(ctx context.Context, v store.Vehicle, past []store.Past) ([]battery.Sample, error) {
	out := make([]battery.Sample, len(past))
	var err error
	for i, p := range past {
		var failed error
		out[i], failed = a.sampled(ctx, v, p)
		err = errors.Join(err, failed)
	}
	return out, err
}

// sampled returns the figures that the report page shows first, with the confirmations and dashboard readings of the
// user. If the report opens without figures, the widest interval that a user confirmed or completed counts.
func (a appServer) sampled(ctx context.Context, v store.Vehicle, p store.Past) (battery.Sample, error) {
	p.Entry = marked(p.Entry, p.Confirmed)
	var err error
	if n := completed(p); n >= 0 {
		if p.Report, err = a.opened(ctx, v, p, n); err != nil {
			return battery.Sample{}, err
		}
	}
	if d, ok := p.Readings[selection(p.Entry)]; ok && p.Start != nil && p.Energy != "" {
		p.Report, err = p.WithDashboard(d, p.Profile)
	}
	return battery.Sample{ID: p.ID, Label: p.Label(), Engine: p.Engine, Imported: p.Created, Corrected: p.Corrected,
		File: p.File, Profile: p.Profile, Report: p.Report}, err
}

// opened loads the figures of interval n, which a history does not have. The report stays as it is if it was deleted in
// the meantime.
func (a appServer) opened(ctx context.Context, v store.Vehicle, p store.Past, n int) (battery.Report, error) {
	e, _, err := a.db.Get(ctx, v, p.ID, false)
	if errors.Is(err, sql.ErrNoRows) {
		return p.Report, nil
	}
	if err != nil {
		return battery.Report{}, err
	}
	r, err := marked(e, p.Confirmed).Select(n)
	return r.Reduced(), err
}

// completed returns the interval that a user made usable, or -1 if there is none or the report needs none.
func completed(p store.Past) int {
	best, widest := -1, 0.0
	if len(p.Intervals) == 0 || p.Selected >= 0 {
		return best
	}
	for i, iv := range p.Intervals {
		_, entered := p.Readings[store.Bounds{Algorithm: p.Algorithm, From: iv.From, To: iv.To}]
		if !iv.Selectable() || iv.Contradictory() && !entered {
			continue
		}
		if width := math.Abs(iv.SOCTo - iv.SOCFrom); best < 0 || width > widest {
			best, widest = i, width
		}
	}
	return best
}

// correct stores the capture date beside the report. The original analysis stays untouched.
func (a appServer) correct(w http.ResponseWriter, r *http.Request) {
	v, ok := a.bound(w, r)
	if !ok {
		return
	}
	day, now := r.PostForm.Get("captured"), time.Now()
	if day != "" {
		if err := battery.CheckDay(day, now); err != nil {
			http.Error(w, "Not saved: "+err.Error()+".", http.StatusUnprocessableEntity)
			return
		}
	}
	id := r.PathValue("id")
	err := a.db.CorrectCapture(r.Context(), session(r), v, now, id, day)
	if testFailed(w, r, storeCapture, err) {
		return
	}
	http.Redirect(w, r, edited(id, r.PostForm), http.StatusSeeOther)
}
