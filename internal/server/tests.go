package server

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/ui"
)

func (a appServer) testRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /tests/{id}", a.showTest)
	m.HandleFunc("GET /tests/{id}/edit", a.showTest)
	m.HandleFunc("GET /tests/{id}/delete", a.showTest)
	m.HandleFunc("POST /tests/{id}", a.updateTest)
	m.HandleFunc("POST /tests/{id}/delete", a.deleteTest)
}

func (a appServer) testPage(w http.ResponseWriter, r *http.Request, v store.Vehicle, p ui.TestPage, status int) {
	page := pageOf(r, v)
	page.Test = &p
	a.render(w, r, page, status)
}

func (a appServer) newTest(w http.ResponseWriter, r *http.Request) {
	v, status := a.subject(r)
	if status != 0 {
		http.NotFound(w, r)
		return
	}
	a.testPage(w, r, v, ui.TestPage{Mode: ui.TestForm}, 200)
}

// showTest answers the entry, its edit form and the confirmation step of a deletion.
func (a appServer) showTest(w http.ResponseWriter, r *http.Request) {
	v, status := a.subject(r)
	if status != 0 {
		http.NotFound(w, r)
		return
	}
	a.showEntry(w, r, v, "")
}

// showEntry answers the owner, or an admin with the place of the entry.
func (a appServer) showEntry(w http.ResponseWriter, r *http.Request, v store.Vehicle, place string) {
	e, err := a.db.Test(r.Context(), v, r.PathValue("id"))
	if testFailed(w, r, storeTest, err) {
		return
	}
	p := ui.TestPage{TestEntry: e, Mode: ui.TestShow}
	switch r.URL.Path {
	case "/tests/" + e.ID + "/edit":
		p.Mode, p.Form = ui.TestForm, testFields(e.IndependentTest)
	case "/tests/" + e.ID + "/delete":
		p.Mode = ui.TestDelete
	default:
		reports, total, err := a.db.Past(r.Context(), v, trendReports)
		if testFailed(w, r, storeReports, err) {
			return
		}
		samples, err := a.samples(r.Context(), v, reports)
		if testFailed(w, r, storeReport, err) {
			return
		}
		p.Compared, p.Reasons = compare(e.IndependentTest, samples)
		p.Newest, p.Total = len(reports), total
	}
	page := foreign(pageOf(r, v), place)
	page.Test = &p
	a.render(w, r, page, 200)
}

// compare sets the entry beside every report with its entries of the user, and counts the reasons against it.
func compare(t battery.IndependentTest, reports []battery.Sample) ([]ui.Comparison, []string) {
	var found []ui.Comparison
	var order []string
	count := map[string]int{}
	for _, e := range reports {
		text, ok := t.Compare(e)
		if ok {
			found = append(found, ui.Comparison{Path: e.Path(), Label: e.Label, Text: text})
			continue
		}
		if count[text]++; count[text] == 1 {
			order = append(order, text)
		}
	}
	reasons := make([]string, 0, len(order))
	for _, text := range order {
		unit := "reports"
		if count[text] == 1 {
			unit = "report"
		}
		reasons = append(reasons, fmt.Sprintf("%d %s: %s", count[text], unit, text))
	}
	return found, reasons
}

func (a appServer) addTest(w http.ResponseWriter, r *http.Request) {
	v, ok := a.boundWithin(w, r, testFormLimit)
	if !ok {
		return
	}
	now := time.Now()
	t, problems := parseTest(r.PostForm, now)
	if len(problems) > 0 {
		a.testPage(w, r, v, ui.TestPage{Mode: ui.TestForm, Form: r.PostForm, Problems: problems}, 422)
		return
	}
	id, err := a.db.AddTest(r.Context(), session(r), v, now, t)
	if testFailed(w, r, storeTestWrite, err) {
		return
	}
	http.Redirect(w, r, "/tests/"+id, http.StatusSeeOther)
}

func (a appServer) updateTest(w http.ResponseWriter, r *http.Request) {
	v, ok := a.boundWithin(w, r, testFormLimit)
	if !ok {
		return
	}
	id, revision, now := r.PathValue("id"), postedRevision(r), time.Now()
	t, problems := parseTest(r.PostForm, now)
	if len(problems) > 0 {
		// The page of an entry that does not belong to the vehicle must stay "not found".
		if _, missing := a.db.Test(r.Context(), v, id); testFailed(w, r, storeTest, missing) {
			return
		}
		p := ui.TestPage{Mode: ui.TestForm, Form: r.PostForm, ID: id, Revision: revision, Problems: problems}
		a.testPage(w, r, v, p, 422)
		return
	}
	if testFailed(w, r, storeTestWrite, a.db.UpdateTest(r.Context(), session(r), v, now, id, revision, t)) {
		return
	}
	http.Redirect(w, r, "/tests/"+id, http.StatusSeeOther)
}

func (a appServer) deleteTest(w http.ResponseWriter, r *http.Request) {
	v, ok := a.bound(w, r)
	if !ok {
		return
	}
	err := a.db.RemoveTest(r.Context(), session(r), v, time.Now(), r.PathValue("id"), postedRevision(r))
	if testFailed(w, r, storeTestWrite, err) {
		return
	}
	http.Redirect(w, r, home(v), http.StatusSeeOther)
}

// session returns the token, so that a write can check it again in its own transaction.
func session(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// postedRevision returns 0, which no entry has, for a missing or malformed value.
func postedRevision(r *http.Request) int {
	n, err := strconv.Atoi(r.PostForm.Get("revision"))
	if err != nil {
		return 0
	}
	return n
}

// testFailed answers a failed access to an entry and reports whether it did.
func testFailed(w http.ResponseWriter, r *http.Request, op cause, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, sql.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, store.ErrDenied):
		http.Error(w, signInAgain, http.StatusUnauthorized)
	case errors.Is(err, store.ErrStale):
		http.Error(w, "The entry changed. Open it again and repeat your change.", http.StatusConflict)
	default:
		fail(w, r, op, "Could not open or save the entry", err)
	}
	return true
}
