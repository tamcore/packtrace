package server

import (
	"cmp"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

const chiefPassword = "synthetic passphrase of the admin"

// driver is a signed-in account.
type driver struct {
	store.Account
	cookie *http.Cookie
}

// chief signs in the first admin.
func chief(t *testing.T, db *store.Store) driver {
	t.Helper()
	const login = "chief"
	ctx, now := t.Context(), time.Now()
	if err := db.CreateFirstAdmin(ctx, login, chiefPassword, now); err != nil {
		t.Fatal(err)
	}
	a, hash, err := db.AccountCredential(ctx, login)
	if err != nil {
		t.Fatal(err)
	}
	token, err := db.SignIn(ctx, a, hash, false, now)
	if err != nil {
		t.Fatal(err)
	}
	return driver{a, &http.Cookie{Name: cookieName, Value: token}}
}

// newcomer adds a user with a password hash that nobody can type, and signs it in.
func newcomer(t *testing.T, db *store.Store, login string) driver {
	t.Helper()
	ctx, now := t.Context(), time.Now()
	a, code, err := db.AddAccount(ctx, chief(t, db).acting(t, db), login, store.RoleUser, now)
	if err != nil {
		t.Fatal(err)
	}
	token, err := db.UseAccountCode(ctx, a, code, "hash of "+login, now)
	if err != nil {
		t.Fatal(err)
	}
	return driver{a, &http.Cookie{Name: cookieName, Value: token}}
}

// acting is an admin that has entered the present password.
func (p driver) acting(t *testing.T, db *store.Store) store.Acting {
	t.Helper()
	hash, err := db.AccountHash(t.Context(), p.Account)
	if err != nil {
		t.Fatal(err)
	}
	return store.Acting{Token: p.cookie.Value, Checked: hash}
}

func (p driver) add(t *testing.T, db *store.Store, vin string) store.Vehicle {
	t.Helper()
	car, _ := store.VehicleFor(vin)
	v, err := db.AddVehicle(t.Context(), p.cookie.Value, p.ID, car, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// vehiclePaths are routes of a vehicle without the vehicle.
var vehiclePaths = []string{"GET ", "GET /trend", "GET /tests/new", "POST " + testsPath, createReport, "POST /profile"}

// addVehicleRoutes replaces the known routes in vehiclePaths by the complete ones.
func addVehicleRoutes(known map[string]bool) {
	for _, path := range vehiclePaths {
		method, rest, _ := strings.Cut(path, " ")
		short := method + " " + cmp.Or(rest, "/{$}")
		if known[short] {
			known[method+" /vehicles/{vehicle}"+rest] = true
		}
		if rest != "" {
			delete(known, short)
		}
	}
}

// garage gives each VIN an account with this vehicle. Posting the VIN to openPath signs in, and the addresses of a page
// of the vehicle need no ID. So most tests need no detail of an account.
type garage struct {
	http.Handler
	t    *testing.T
	db   *store.Store
	cars map[string]store.Vehicle // by token
}

const openPath = "/open"

// Texts of many cases.
const (
	firstCar         = "Vehicle 1 · VIN ending 0001"
	anotherAccount   = "another account"
	publicUpload     = "public upload"
	tooLarge         = "larger than 16 MiB"
	incompleteUpload = "upload is incomplete"
)

func openReq(vin string) *http.Request { return post(openPath, url.Values{fieldVIN: {vin}}, nil) }

func newGarage(t *testing.T, db *store.Store) *garage { return garageOf(t, db, New(db, false)) }

func garageOf(t *testing.T, db *store.Store, h http.Handler) *garage {
	return &garage{h, t, db, map[string]store.Vehicle{}}
}

// ownerLogin has only the end of the VIN, because no page may show all of it.
func ownerLogin(vin string) string { return "owner-" + strings.ToLower(vin[12:]) }

// ownedCar returns the vehicle for a VIN in a garage. It is empty before the first login.
func ownedCar(t *testing.T, db *store.Store, vin string) store.Vehicle {
	t.Helper()
	a, _, err := db.AccountCredential(t.Context(), ownerLogin(vin))
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == "" {
		return store.Vehicle{}
	}
	car, _ := store.VehicleFor(vin)
	v, err := db.VehicleByVIN(t.Context(), a.ID, car)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	return v
}

func (g *garage) enter(vin string) *http.Cookie {
	g.t.Helper()
	ctx := g.t.Context()
	a, hash, err := g.db.AccountCredential(ctx, ownerLogin(vin))
	if err != nil {
		g.t.Fatal(err)
	}
	p := driver{Account: a}
	if a.ID == "" {
		p = newcomer(g.t, g.db, ownerLogin(vin))
		p.add(g.t, g.db, vin)
	} else {
		token, err := g.db.SignIn(ctx, a, hash, false, time.Now())
		if err != nil {
			g.t.Fatal(err)
		}
		p.cookie = &http.Cookie{Name: cookieName, Value: token}
	}
	g.cars[p.cookie.Value] = ownedCar(g.t, g.db, vin)
	return p.cookie
}

// car also finds the vehicle after a restart of the server.
func (g *garage) car(token string) (store.Vehicle, bool) {
	if v, ok := g.cars[token]; ok || token == "" {
		return v, ok
	}
	a, err := g.db.SignedIn(g.t.Context(), token, time.Now())
	if err != nil || !strings.HasPrefix(a.Login, ownerLogin(testVIN)[:6]) {
		return store.Vehicle{}, false
	}
	list, err := g.db.Vehicles(g.t.Context(), a.ID)
	if err != nil || len(list) == 0 {
		return store.Vehicle{}, false
	}
	return list[0], true
}

func (g *garage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == openPath {
		http.SetCookie(w, g.enter(strings.ToUpper(r.PostFormValue(fieldVIN))))
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	path := strings.TrimSuffix(r.URL.Path, "/")
	mine := path == "" && r.URL.Query().Has("page") // My reports, which has no vehicle in its address
	if !mine && slices.Contains(vehiclePaths, r.Method+" "+path) {
		if v, ok := g.car(session(r)); ok {
			r = r.Clone(r.Context())
			r.URL.Path = home(v) + path
		}
	}
	g.Handler.ServeHTTP(w, r)
}

// oldReport saves a report in the history of a VIN, as earlier versions did, and returns its address.
func oldReport(t *testing.T, db *store.Store, name string) string {
	t.Helper()
	src := fixture(t, startFile)
	r, err := battery.Analyze([]string{src})
	if err != nil {
		t.Fatal(err)
	}
	car, _ := store.VehicleFor(testVIN)
	id, err := db.Save(t.Context(), car, time.Now(), r, automatic(t), []string{src}, name)
	if err != nil {
		t.Fatal(err)
	}
	return "/reports/" + id
}
