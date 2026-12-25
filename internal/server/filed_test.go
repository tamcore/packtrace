package server

import (
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	adminReports = "/admin/reports"
	formerName   = "Former trip"
	publicName   = "Public trip"
	loginB       = "bert"
	unknownPage  = "404 page not found\n"
)

// archive has the entries of an account, of a deleted account and of a VIN history, all for the same VIN.
type archive struct {
	h                   http.Handler
	db                  *store.Store
	dir                 string
	admin, a            driver
	own, former, public string // addresses of the reports
	entry               string // address of a battery test of the account
}

func fullArchive(t *testing.T) archive {
	t.Helper()
	h, db, dir := openApp(t)
	x := archive{h: h, db: db, dir: dir, admin: chief(t, db), a: newcomer(t, db, loginA)}
	v := x.a.add(t, db, testVIN)
	x.own = saveFor(t, h, x.a.cookie, v, canaryName)
	x.entry = check(t, h, confirmForm(x.a.cookie, home(v)+testsPath, matchingForm()), 303).Header().Get("Location")
	b := newcomer(t, db, loginB)
	x.former = saveFor(t, h, b.cookie, b.add(t, db, testVIN), formerName)
	if err := db.DeleteAccount(t.Context(), x.admin.cookie.Value, b.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	file := uploadNamed(t, login(t, h, testVIN), publicName, fixture(t, startFile))
	x.public = check(t, h, file, 303).Header().Get("Location")
	return x
}

func TestAdminReadsEveryEntry(t *testing.T) {
	x := fullArchive(t)
	list := page(t, x.h, x.admin.cookie, adminReports)
	contains(t, list, canaryName, formerName, publicName, testCompany, loginA+" · Vehicle 1 · VIN ending 0001",
		"Deleted account · Vehicle 1", "VIN history ", "battery tests <em>4</em>")
	left := page(t, x.h, x.admin.cookie, adminReports+"?owner=none")
	contains(t, left, formerName, publicName, "battery tests <em>2</em>")
	lacks(t, left, canaryName, testCompany)
	for path, name := range map[string]string{x.own: canaryName, x.former: formerName, x.public: publicName} {
		contains(t, page(t, x.h, x.admin.cookie, "/admin"+path), name, "← All reports", "Only the owner can change")
		contains(t, printed(t, page(t, x.h, x.admin.cookie, "/admin"+path+"/pdf")), name)
	}
	contains(t, page(t, x.h, x.admin.cookie, "/admin"+x.entry), testCompany, loginA+" · Vehicle 1")
	lacks(t, page(t, x.h, x.admin.cookie, "/"), canaryName, formerName, publicName)
}

var (
	rowLink = regexp.MustCompile(`(?s)<a class="row" href="([^"]+)">(.*?)</a>`)
	markup  = regexp.MustCompile(`<[^>]*>`)
)

// rows returns the visible text of each entry in a list by its address.
func rows(body string) map[string]string {
	out := map[string]string{}
	for _, m := range rowLink.FindAllStringSubmatch(body, -1) {
		out[m[1]] = markup.ReplaceAllString(m[2], "")
	}
	return out
}

// Former accounts can have vehicles with the same number and VIN ending, and reports with the same name.
func TestAdminTellsEqualEntriesOfFormerAccountsApart(t *testing.T) {
	h, db, _ := openApp(t)
	admin := chief(t, db)
	want := map[string]string{} // the ID by the address
	for _, name := range []string{loginA, loginB} {
		b := newcomer(t, db, name)
		v := b.add(t, db, testVIN)
		for _, path := range []string{saveFor(t, h, b.cookie, v, formerName),
			check(t, h, confirmForm(b.cookie, home(v)+testsPath, matchingForm()), 303).Header().Get("Location")} {
			want["/admin"+path] = path[strings.LastIndex(path, "/")+1:]
		}
		for path, text := range rows(page(t, h, b.cookie, "/")) {
			if strings.Contains(text, " ID: ") {
				t.Error("My reports shows an ID", path, text)
			}
		}
		if err := db.DeleteAccount(t.Context(), admin.cookie.Value, b.ID, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	got := rows(page(t, h, admin.cookie, adminReports+"?owner=none"))
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for path, id := range want {
		if !strings.Contains(got[path], " ID: "+id) {
			t.Errorf("no visible ID in %s: %q", path, got[path])
		}
	}
}

func TestAdminChangesNoEntryOfAnotherAccount(t *testing.T) {
	x := fullArchive(t)
	for _, path := range []string{x.own, x.own + "/latest", x.former, x.public, x.entry} {
		lacks(t, page(t, x.h, x.admin.cookie, "/admin"+path), `action="/reports`, `action="/tests`, `/edit"`, `/delete"`)
	}
	before := contents(t, x.dir)
	for route := range routes(t) {
		method, path, _ := strings.Cut(route, " ")
		kind, rest, found := strings.Cut(path, "{id}")
		if method != http.MethodPost || !found || kind != "/reports/" && kind != "/tests/" {
			continue
		}
		for _, entry := range []string{x.own, x.former, x.public, x.entry} {
			if strings.HasPrefix(entry, kind) {
				check(t, x.h, confirmForm(x.admin.cookie, entry+rest, revised(matchingForm(), "1")), http.StatusNotFound)
			}
		}
	}
	if !reflect.DeepEqual(contents(t, x.dir), before) {
		t.Error("an admin changed an entry of another account")
	}
}

// noArchive is only for the names of the routes.
var noArchive = archive{admin: driver{cookie: &http.Cookie{}}}

// adminAnswers has a request for every route that shows an admin the entries of others.
func adminAnswers(x archive) map[string]*http.Request {
	see := func(path string) *http.Request { return visit("/admin"+path, x.admin.cookie) }
	return map[string]*http.Request{
		"GET /admin/reports":                 see("/reports"),
		"GET /admin/reports/{id}":            see(x.own),
		"GET /admin/reports/{id}/pdf":        see(x.own + "/pdf"),
		"GET /admin/reports/{id}/latest":     see(x.own + "/latest"),
		"GET /admin/reports/{id}/latest/pdf": see(x.own + "/latest/pdf"),
		"GET /admin/tests/{id}":              see(x.entry),
		"GET /admin/reports/{id}/assign":     see(x.own + "/assign"),
		"GET /admin/tests/{id}/assign":       see(x.entry + "/assign"),
		"POST /admin/reports/{id}/assign":    x.post(x.own, assignTo(x.admin, "", x.own)),
		"POST /admin/tests/{id}/assign":      x.post(x.entry, assignTo(x.admin, "", x.entry)),
	}
}

func TestOnlyAnAdminOpensThePagesOfAnAdmin(t *testing.T) {
	x := fullArchive(t)
	open := login(t, x.h, testVIN)
	for route, r := range adminAnswers(x) {
		check(t, x.h, r, http.StatusOK)
		path := r.URL.Path
		if r.Method != http.MethodGet {
			continue // see TestOnlyAnAdminMovesEntries
		}
		if body := check(t, x.h, visit(path, x.a.cookie), http.StatusNotFound).Body.String(); body != unknownPage {
			t.Errorf("%s for the owner: %q", route, body)
		}
		for _, r := range []*http.Request{visit(path, open), fetch(path)} {
			check(t, x.h, r, http.StatusUnauthorized)
		}
	}
	for _, id := range []string{"x", "%00", "%ff", unknownReport, strings.ToUpper(reportID(x.own))} {
		check(t, x.h, visit(adminReports+"/"+id, x.admin.cookie), http.StatusNotFound)
		check(t, x.h, visit("/admin/tests/"+id, x.admin.cookie), http.StatusNotFound)
	}
	for _, number := range []string{"0", "-1", "x", "1e9", "99999999999999999999", "%00"} {
		check(t, x.h, visit(adminReports+"?page="+number, x.admin.cookie), http.StatusNotFound)
	}
}

// second signs in another admin.
func (x archive) second(t *testing.T) driver {
	t.Helper()
	ctx, now, second := t.Context(), time.Now(), newcomer(t, x.db, "second")
	if err := x.db.SetRole(ctx, x.admin.acting(t, x.db), second.ID, store.RoleAdmin, now); err != nil {
		t.Fatal(err)
	}
	token, err := x.db.SignIn(ctx, second.Account, "hash of second", false, now)
	if err != nil {
		t.Fatal(err)
	}
	return driver{second.Account, &http.Cookie{Name: cookieName, Value: token}}
}

// demotion returns a function that takes the role of the admin away, by another admin.
func (x archive) demotion(t *testing.T) func() error {
	t.Helper()
	by := store.Acting{Token: x.second(t).cookie.Value}
	return func() error { return x.db.SetRole(t.Context(), by, x.admin.ID, store.RoleUser, time.Now()) }
}

func TestFormerAdminGetsNoData(t *testing.T) {
	t.Parallel()
	for route := range adminAnswers(noArchive) {
		t.Run(route, func(t *testing.T) {
			x := fullArchive(t)
			end, ended := x.demotion(t), false
			r := adminAnswers(x)[route]
			r = r.WithContext(&afterCheck{r.Context(), func() { ended = end() == nil }})
			if w := check(t, x.h, r, http.StatusUnauthorized); !ended || w.Body.Len() > 100 {
				t.Error(ended, w.Body)
			}
		})
	}
}

func TestLinksOfAnAdminWork(t *testing.T) {
	t.Parallel()
	x := fullArchive(t)
	seen := crawl(t, x.h, x.admin.cookie, adminReports, func(body string) { lacks(t, body, "Close vehicle") })
	for _, want := range []string{"/admin" + x.own + "/latest", "/admin" + x.public, "/admin" + x.entry,
		adminReports + "?owner=none"} {
		if !seen[want] {
			t.Error("no link to", want)
		}
	}
}

func TestPagesOfTheListOfAnAdmin(t *testing.T) {
	t.Parallel()
	const total = 205
	h, db, _ := openApp(t)
	admin := chief(t, db)
	car, _ := store.VehicleFor(testVIN)
	for i := range total {
		_, err := db.Save(t.Context(), car, time.Unix(int64(i), 0), battery.Report{}, automatic(t), []string{"x"},
			"Trip "+strconv.Itoa(i))
		if err != nil {
			t.Fatal(err)
		}
	}
	first := page(t, h, admin.cookie, adminReports)
	contains(t, first, "Trip 204<", "Trip 105<", "Page 1 of 3", `href="/admin/reports?page=2"`,
		"battery tests <em>205</em>")
	lacks(t, first, "Trip 104<", "Newer")
	last := page(t, h, admin.cookie, adminReports+"?page=3&owner=none")
	contains(t, last, "Trip 4<", "Trip 0<", `href="/admin/reports?owner=none&amp;page=2"`)
	lacks(t, last, "Trip 5<", "Older")
	check(t, h, visit(adminReports+"?page=4", admin.cookie), http.StatusNotFound)
}
