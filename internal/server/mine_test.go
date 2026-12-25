package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

func inList(v store.Vehicle) string { return "/?vehicle=" + v.Key }

func TestMyReportsTellVehiclesWithOneEndingApart(t *testing.T) {
	h, db, _ := openApp(t)
	a, b := newcomer(t, db, loginA), newcomer(t, db, "bert")
	one, two, foreign := a.add(t, db, testVIN), a.add(t, db, siblingVIN), b.add(t, db, testVIN)
	saveFor(t, h, a.cookie, one, "report one")
	saveFor(t, h, a.cookie, two, "report two")
	saveFor(t, h, b.cookie, foreign, neighbourName)
	check(t, h, confirmForm(a.cookie, home(two)+testsPath, minimal()), 303)
	provider := minimal().Get("provider")

	body := page(t, h, a.cookie, "/")
	contains(t, body, "report one", "report two", provider, "<p>Vehicle 1 · VIN ending 0001</p>",
		"<p>Vehicle 2 · VIN ending 0001</p>", "Reports and battery tests <em>3</em>", `<option value="`+one.Key+`">`)
	lacks(t, body, neighbourName, testVIN, siblingVIN, foreign.Key, "Page 1")
	if strings.Index(body, provider) > strings.Index(body, "report two") ||
		strings.Index(body, "report two") > strings.Index(body, "report one") {
		t.Error("the newest entry is not first")
	}
	body = page(t, h, a.cookie, inList(one))
	contains(t, body, "report one", "Reports and battery tests <em>1</em>", `<option value="`+one.Key+`" selected>`)
	lacks(t, body, "report two", provider, "<p>Vehicle 2")
	body = page(t, h, a.cookie, inList(two))
	contains(t, body, "report two", provider)
	lacks(t, body, "report one")
	contains(t, page(t, h, b.cookie, "/"), neighbourName)
	for _, path := range []string{inList(foreign), "/?vehicle=x", "/?vehicle=%00", "/?page=0", "/?page=-1", "/?page=x",
		"/?page=2", "/?page=99999999999999999999"} {
		check(t, h, visit(path, a.cookie), http.StatusNotFound)
	}
}

func TestEmptyListOfAnAccount(t *testing.T) {
	h, db, _ := openApp(t)
	a := newcomer(t, db, loginA)
	contains(t, page(t, h, a.cookie, "/"), "You have no vehicle yet", "No reports yet")
	v := a.add(t, db, testVIN)
	body := page(t, h, a.cookie, inList(v))
	contains(t, body, "No reports yet", `href="`+home(v)+`"`)
	lacks(t, body, "You have no vehicle yet")
}

func TestPagesOfMyReports(t *testing.T) {
	h, db, _ := openApp(t)
	a := newcomer(t, db, loginA)
	one, two := a.add(t, db, testVIN), a.add(t, db, siblingVIN)
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	for i := range store.PageSize {
		at := time.Unix(int64(1000+i), 0)
		if _, err = db.Save(t.Context(), one, at, battery.Report{}, p, []string{"x"}, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Save(t.Context(), two, time.Unix(1, 0), battery.Report{}, p, []string{"x"}, canaryName); err != nil {
		t.Fatal(err)
	}
	first, last := page(t, h, a.cookie, "/"), page(t, h, a.cookie, "/?page=2")
	contains(t, first, "Page 1 of 2", `href="/?page=2"`)
	lacks(t, first, canaryName, "← Newer")
	contains(t, last, "Page 2 of 2", canaryName, `href="/?page=1"`)
	lacks(t, last, "Older →")
	if n := strings.Count(first, `href="/reports/`); n != store.PageSize {
		t.Error(n, "reports on the first page")
	}
	lacks(t, page(t, h, a.cookie, inList(one)), "Page 1")
	if _, err = db.Save(t.Context(), one, time.Unix(1, 0), battery.Report{}, p, []string{"y"}, ""); err != nil {
		t.Fatal(err)
	}
	contains(t, page(t, h, a.cookie, inList(one)), `href="/?page=2&amp;vehicle=`+one.Key+`"`)
}
