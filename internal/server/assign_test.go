package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/ui"
)

const (
	fieldReport  = "report"
	fieldTest    = "test"
	fieldAccount = "account"
	fieldPlace   = "place"
)

// moveForm selects entries by their addresses.
func moveForm(action string, entries ...string) url.Values {
	form := url.Values{fieldAction: {action}}
	for _, path := range entries {
		if id, ok := strings.CutPrefix(path, "/reports/"); ok {
			form.Add(fieldReport, id)
			continue
		}
		form.Add(fieldTest, strings.TrimPrefix(path, testsPath+"/"))
	}
	return form
}

var hidden = regexp.MustCompile(`<input type="hidden" name="([a-z]+)" value="([^"]*)">`)

// fields returns the hidden fields of a page.
func fields(body string) url.Values {
	out := url.Values{}
	for _, m := range hidden.FindAllStringSubmatch(body, -1) {
		out.Add(m[1], m[2])
	}
	return out
}

// post sends a form for the place that the page of the selection shows now.
func (x archive) post(entry string, form url.Values) *http.Request {
	if w := httptest.NewRecorder(); entry != "" {
		x.h.ServeHTTP(w, visit("/admin"+entry+"/assign", x.admin.cookie))
		form.Set(fieldPlace, fields(w.Body.String()).Get(fieldPlace))
	}
	return confirmForm(x.admin.cookie, "/admin"+entry+"/assign", form)
}

func assignTo(p driver, vin string, entries ...string) url.Values {
	form := moveForm(ui.MoveAssign, entries...)
	form.Set(fieldAccount, p.ID)
	form.Set(fieldVIN, vin)
	return form
}

// sure confirms the action.
func sure(form url.Values) url.Values {
	form.Set(fieldConfirm, confirmed)
	return form
}

func TestAssignmentOfAReport(t *testing.T) {
	t.Parallel()
	for name, source := range map[string]func(archive) (string, string){
		"account":         func(x archive) (string, string) { return x.own, "" },
		"deleted account": func(x archive) (string, string) { return x.former, "" },
		"VIN history":     func(x archive) (string, string) { return x.public, testVIN },
	} {
		t.Run(name, func(t *testing.T) {
			x := fullArchive(t)
			report, vin := source(x)
			target := newcomer(t, x.db, "receiver")
			v := target.add(t, x.db, testVIN)
			saveFor(t, x.h, target.cookie, v, neighbourName)
			body := page(t, x.h, x.admin.cookie, "/admin"+report+"/assign")
			contains(t, body, `value="`+reportID(report)+`" checked`, ">receiver<")
			if strings.Contains(body, `name="vin"`) != (vin != "") {
				t.Error("asks for the VIN:", vin == "")
			}
			before := contents(t, x.dir)
			ask := check(t, x.h, x.post(report, assignTo(target, vin, report)), http.StatusOK).Body.String()
			contains(t, ask, "Assign these entries?", "<b>receiver</b>", "already has an equal recording", "Assign 1 entry")
			if !reflect.DeepEqual(contents(t, x.dir), before) {
				t.Error("changed something without a confirmation")
			}
			check(t, x.h, x.post(report, sure(assignTo(target, vin, report))), http.StatusSeeOther)
			check(t, x.h, visit(report, target.cookie), http.StatusOK)
			contains(t, page(t, x.h, target.cookie, home(v)), "Saved reports <em>2</em>")
			contains(t, page(t, x.h, x.admin.cookie, "/admin"+report), "receiver · Vehicle 1")
		})
	}
}

func TestAssignmentLeavesTheOtherEntries(t *testing.T) {
	x := fullArchive(t)
	target := newcomer(t, x.db, "receiver")
	ask := check(t, x.h, x.post(x.own, assignTo(target, "", x.own)), http.StatusOK).Body.String()
	contains(t, ask, "stay at their place: 1.")
	lacks(t, ask, testCompany, "equal recording")
	check(t, x.h, x.post(x.own, sure(assignTo(target, "", x.own))), http.StatusSeeOther)
	check(t, x.h, visit(x.own, x.a.cookie), http.StatusNotFound)
	check(t, x.h, visit(x.own, target.cookie), http.StatusOK)
	check(t, x.h, visit(x.entry, target.cookie), http.StatusNotFound)
	if _, err := x.db.SignedIn(t.Context(), x.a.cookie.Value, time.Now()); err == nil {
		t.Error("the earlier owner is still signed in")
	}
	contains(t, page(t, x.h, x.admin.cookie, "/admin"+x.entry), loginA+" · Vehicle 1")
}

func TestDeletionOfUnownedEntries(t *testing.T) {
	x := fullArchive(t)
	contains(t, page(t, x.h, x.admin.cookie, "/admin"+x.former+"/assign"), "Check the deletion")
	lacks(t, page(t, x.h, x.admin.cookie, "/admin"+x.own+"/assign"), "Check the deletion")
	before := contents(t, x.dir)
	ask := check(t, x.h, x.post(x.public, moveForm(ui.MoveDelete, x.public)), http.StatusOK).Body.String()
	contains(t, ask, "Delete these entries?", publicName, "You cannot undo this", "No entry stays")
	check(t, x.h, x.post(x.own, sure(moveForm(ui.MoveDelete, x.own))), http.StatusBadRequest)
	if !reflect.DeepEqual(contents(t, x.dir), before) {
		t.Error("changed something without a confirmation, or an entry of an account")
	}
	check(t, x.h, x.post(x.public, sure(moveForm(ui.MoveDelete, x.public))), http.StatusSeeOther)
	check(t, x.h, visit("/admin"+x.public, x.admin.cookie), http.StatusNotFound)
	for _, path := range []string{x.own, x.former, x.entry} {
		check(t, x.h, visit("/admin"+path, x.admin.cookie), http.StatusOK)
	}
}

func TestRefusedMoveChangesNothing(t *testing.T) {
	x := fullArchive(t)
	target := newcomer(t, x.db, "receiver")
	nobody := driver{ID: unknownReport}
	invalid := func(change func(url.Values)) url.Values {
		form := assignTo(target, "", x.own)
		change(form)
		return form
	}
	before := contents(t, x.dir)
	for name, c := range map[string]struct {
		entry  string
		form   url.Values
		status int
	}{
		"nothing selected":     {x.own, assignTo(target, ""), 422},
		"no account":           {x.own, moveForm(ui.MoveAssign, x.own), 422},
		"unknown account":      {x.own, assignTo(nobody, "", x.own), 422},
		"the same account":     {x.own, assignTo(x.a, "", x.own), 422},
		"no VIN":               {x.public, assignTo(target, "", x.public), 422},
		"another VIN":          {x.public, assignTo(target, siblingVIN, x.public), 422},
		"entry of another":     {x.own, assignTo(target, "", x.own, x.former), 409},
		"entry twice":          {x.own, assignTo(target, "", x.own, x.own), 409},
		"NUL as a report":      {x.own, assignTo(target, "", x.own, "/reports/\x00"), 409},
		"invalid as a test":    {x.own, assignTo(target, "", x.own, testsPath+"/\xff"), 409},
		"no action":            {x.own, invalid(func(f url.Values) { f.Del(fieldAction) }), 400},
		"unknown action":       {x.own, invalid(func(f url.Values) { f.Set(fieldAction, "x") }), 400},
		"invalid account text": {x.own, invalid(func(f url.Values) { f.Set(fieldAccount, "\x00") }), 422},
	} {
		w := check(t, x.h, x.post(c.entry, sure(c.form)), c.status)
		if c.status != 400 {
			contains(t, w.Body.String(), `role="alert"`, "othing ")
		}
		lacks(t, w.Body.String(), "Assign these entries?")
		if name == "" {
			t.Error("no name")
		}
	}
	stale := post("/admin"+x.own+"/assign", sure(assignTo(target, "", x.own)), x.admin.cookie)
	check(t, x.h, stale, http.StatusConflict)
	if !reflect.DeepEqual(contents(t, x.dir), before) {
		t.Error("a refused form changed something")
	}
}

// Two admins work on the same entry. The second one is faster, so the confirmation of the first one names an old place.
func TestConfirmationOfAnOldPlaceMovesNothing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		entry  func(archive) string
		action string
		vin    string
	}{
		"report":                          {func(x archive) string { return x.own }, ui.MoveAssign, ""},
		"battery test":                    {func(x archive) string { return x.entry }, ui.MoveAssign, ""},
		"report of a VIN history":         {func(x archive) string { return x.public }, ui.MoveAssign, testVIN},
		"deletion in a VIN history":       {func(x archive) string { return x.public }, ui.MoveDelete, testVIN},
		"deletion after an account ended": {func(x archive) string { return x.former }, ui.MoveDelete, ""},
	} {
		t.Run(name, func(t *testing.T) {
			x := fullArchive(t)
			entry := c.entry(x)
			form := assignTo(newcomer(t, x.db, "receiver"), c.vin, entry)
			form.Set(fieldAction, c.action)
			late := fields(check(t, x.h, x.post(entry, form), http.StatusOK).Body.String())
			late.Set(fieldAction, c.action)
			early := fields(page(t, x.h, x.admin.cookie, "/admin"+entry+"/assign"))

			other, faster := x, newcomer(t, x.db, "faster")
			other.admin = x.second(t)
			check(t, x.h, other.post(entry, sure(assignTo(faster, c.vin, entry))), http.StatusSeeOther)
			before := contents(t, x.dir)
			for _, old := range []url.Values{late, early} {
				for k, v := range form {
					if old[k] == nil {
						old[k] = v
					}
				}
				w := check(t, x.h, confirmForm(x.admin.cookie, "/admin"+entry+"/assign", old), http.StatusConflict)
				contains(t, w.Body.String(), entriesMoved, "faster · Vehicle 1")
			}
			if !reflect.DeepEqual(contents(t, x.dir), before) {
				t.Error("an old confirmation changed something")
			}
			check(t, x.h, visit(entry, faster.cookie), http.StatusOK)
		})
	}
}

func TestOnlyAnAdminMovesEntries(t *testing.T) {
	x := fullArchive(t)
	target := newcomer(t, x.db, "receiver")
	open := &http.Cookie{Name: "x", Value: "x"}
	before := contents(t, x.dir)
	for _, entry := range []string{x.own, x.former, x.public, x.entry} {
		for c, status := range map[*http.Cookie]int{x.a.cookie: 404, target.cookie: 404, open: 401} {
			form := sure(assignTo(target, testVIN, entry))
			check(t, x.h, confirmForm(c, "/admin"+entry+"/assign", form), status)
			check(t, x.h, visit("/admin"+entry+"/assign", c), status)
		}
	}
	if !reflect.DeepEqual(contents(t, x.dir), before) {
		t.Error("a user moved an entry")
	}
}

// moveRoutes are the routes of an admin that change entries.
var moveRoutes = []string{"POST /admin/reports/{id}/assign", "POST /admin/tests/{id}/assign"}

func TestFormerAdminMovesNothing(t *testing.T) {
	for i, route := range moveRoutes {
		t.Run(route, func(t *testing.T) {
			x := fullArchive(t)
			end := x.demotion(t)
			entry := []string{x.own, x.entry}[i]
			r := x.post(entry, sure(assignTo(newcomer(t, x.db, "receiver"), "", entry)))
			var before map[string][]string
			r.Body = io.NopCloser(&trigger{r.Body, func() {
				if err := end(); err != nil {
					t.Error(err)
				}
				before = contents(t, x.dir)
			}})
			check(t, x.h, r, http.StatusUnauthorized)
			if before == nil || !reflect.DeepEqual(contents(t, x.dir), before) {
				t.Error("moved an entry after the end of the role")
			}
		})
	}
}

func TestAdminAssignsAnOwnReportAndSignsInAgain(t *testing.T) {
	x := fullArchive(t)
	v := x.admin.add(t, x.db, testVIN)
	report := saveFor(t, x.h, x.admin.cookie, v, "Trip of the admin")
	w := check(t, x.h, x.post(report, sure(assignTo(x.a, "", report))), http.StatusSeeOther)
	if to := w.Header().Get("Location"); to != "/" {
		t.Error("leads to", to)
	}
	check(t, x.h, visit(report, x.a.cookie), http.StatusOK)
}
