package server

import (
	"cmp"
	"net/http"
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

func accountApp(db *store.Store) http.Handler {
	a := newApp(db, false, battery.Shipped)
	a.accounts = true
	return a.routes()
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

// vehiclePaths are the routes of a vehicle of an account that a vehicle session also has, without the vehicle.
var vehiclePaths = []string{"GET ", "GET /trend", "GET /tests/new", "POST " + testsPath, createReport, "POST /profile"}

// addVehicleRoutes adds the routes in vehiclePaths that are known for a vehicle session.
func addVehicleRoutes(known map[string]bool) {
	for _, path := range vehiclePaths {
		method, rest, _ := strings.Cut(path, " ")
		if known[method+" "+cmp.Or(rest, "/{$}")] {
			known[method+" /vehicles/{vehicle}"+rest] = true
		}
	}
}

// garage gives the requests of a vehicle session to accounts, so that the cases for a vehicle session also test an
// account session. Opening a VIN creates an account with this vehicle.
type garage struct {
	http.Handler
	t    *testing.T
	db   *store.Store
	cars map[string]store.Vehicle // by token
}

func newGarage(t *testing.T, db *store.Store) *garage {
	return &garage{accountApp(db), t, db, map[string]store.Vehicle{}}
}

func (g *garage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/open" || r.URL.Path == "/enroll" {
		vin := r.PostFormValue(fieldVIN)
		p := newcomer(g.t, g.db, "owner-"+strings.ToLower(vin[12:]))
		g.cars[p.cookie.Value] = p.add(g.t, g.db, vin)
		http.SetCookie(w, p.cookie)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if v, ok := g.cars[session(r)]; ok {
		path := strings.TrimSuffix(r.URL.Path, "/")
		mine := path == "" && r.URL.Query().Has("page") // My reports, which has no vehicle in its address
		if !mine && slices.Contains(vehiclePaths, r.Method+" "+path) {
			r = r.Clone(r.Context())
			r.URL.Path = home(v) + path
		}
	}
	g.Handler.ServeHTTP(w, r)
}
