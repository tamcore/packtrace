package server

import (
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/pgtest"
	"github.com/tamcore/packtrace/internal/store"
)

// webWrites has a valid request for every route that changes the stored data of an open vehicle. A name after "#"
// is a second case of the same route.
var webWrites = map[string]func(*testing.T, http.Handler, *store.Store) *http.Request{
	"POST /reports": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		return upload(t, login(t, h, testVIN), fixture(t, startFile))
	},
	"POST /reports#archive": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		return upload(t, login(t, h, testVIN), zipped(threeTrips(t)...))
	},
	"POST /import#archive": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		check(t, h, upload(t, c, zipped(append(threeTrips(t), atRest(t, 9))...)), 303)
		id := importID.FindStringSubmatch(page(t, h, c, reviewPath))
		return leave(c, id[1], "", "4")
	},
	"POST /import": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		check(t, h, uploadAs(t, c, askFirst, fixture(t, startFile)), 303)
		id := importID.FindStringSubmatch(page(t, h, c, reviewPath))
		return answer(c, id[1], saveAction, defaultProfile)
	},
	"POST /reports/{id}/name": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		return rename(c, imported(t, h, c, fixture(t, startFile)), tripName)
	},
	"POST /reports/{id}/intervals": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		return confirmForm(c, imported(t, h, c, fixture(t, "duplicates.csv"))+"/intervals", bounds(t, "false"))
	},
	"POST /reports/{id}/dashboard": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		files := upload(t, c, fixture(t, "conflict-start.txt"), fixture(t, "conflict-end.txt"))
		path := check(t, h, files, 303).Header().Get("Location")
		return confirmForm(c, path+"/dashboard", dashboardForm("100", "12"))
	},
	"POST /reports/{id}/captured#set": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		return capture(c, imported(t, h, c, fixture(t, startFile)), "2026-01-02")
	},
	"POST /reports/{id}/captured#clear": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		path := imported(t, h, c, fixture(t, startFile))
		check(t, h, capture(c, path, "2026-01-02"), 303)
		return capture(c, path, "")
	},
	"POST /profile#remember": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		return prefer(login(t, h, testVIN), "remember", defaultProfile)
	},
	"POST /profile#clear": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		check(t, h, prefer(c, "remember", defaultProfile), 303)
		return prefer(c, "clear", "")
	},
	"POST /tests": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		return confirmForm(login(t, h, testVIN), testsPath, matchingForm())
	},
	"POST /tests/{id}": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		return confirmForm(c, entered(t, h, c, minimal()), revised(matchingForm(), "1"))
	},
	"POST /tests/{id}/delete": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		c := login(t, h, testVIN)
		return confirmForm(c, entered(t, h, c, minimal())+"/delete", revised(url.Values{}, "1"))
	},
	"POST /password#change": func(t *testing.T, h http.Handler, db *store.Store) *http.Request {
		const next = "another synthetic passphrase"
		return confirmForm(enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303), "/password",
			url.Values{fieldCurrent: {password}, fieldNew: {next}, fieldRepeat: {next}})
	},
	"POST /password#remove": func(t *testing.T, h http.Handler, db *store.Store) *http.Request {
		return confirmForm(enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303), "/password",
			url.Values{fieldCurrent: {password}, fieldAction: {removeAction}})
	},
}

// ownAccount is the reason for the routes in ownWrites.
const ownAccount = "needs the session of an account, see TestEndedSessionChangesNoAccount"

// adminOnly is the reason for the routes in adminRequests.
const adminOnly = "needs the session of an admin, see TestAdminRoutesNeedAnAdmin"

// withoutSession lists the routes that need no open vehicle, with the check that they have instead.
var withoutSession = map[string]string{
	"POST /open":     "opens a session with the VIN and the password",
	"POST /close":    "ends its own session only",
	"POST /enroll":   "needs a setup code, which it uses up in the same transaction",
	"POST /sign-in":  "opens a session with the username and the password",
	"POST /sign-out": "ends its own session only",
	"POST /code":     "needs a one-time code, which it uses up in the same transaction",

	"POST /account/username": ownAccount,
	"POST /account/password": ownAccount,
	"POST /account/sign-out": ownAccount,

	"POST /admin/accounts":               adminOnly,
	"POST /admin/accounts/{id}/code":     adminOnly,
	"POST /admin/accounts/{id}/username": adminOnly,
	"POST /admin/accounts/{id}/role":     adminOnly,
	"POST /admin/accounts/{id}/delete":   adminOnly,
	"POST /upload":                       "saves a new public report, which belongs to no session",
	"POST /upload/answer":                "saves a new public report, which belongs to no session",
	"POST /drop":                         "authorizes after the upload and saves with the session that it opened or found",
	"POST /drop/open":                    "authorizes after the form and saves with the session that it opened or found",
}

// routes reads the patterns from the source, so that a new route cannot be missing. The value marks a route that can
// write.
func routes(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	call := regexp.MustCompile(`\.Handle(?:Func)?\(`)
	literal := regexp.MustCompile(`\.Handle(?:Func)?\("([^"]+)"`)
	out := map[string]bool{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		found := literal.FindAllStringSubmatch(string(src), -1)
		if len(found) != len(call.FindAllString(string(src), -1)) {
			t.Errorf("%s: write the pattern of each route as a literal", name)
		}
		for _, m := range found {
			out[m[1]] = !strings.HasPrefix(m[1], "GET ")
		}
	}
	return out
}

// A new route fails here until it has a case in webWrites or a reason in withoutSession.
func TestEveryChangingRouteIsKnown(t *testing.T) {
	known := map[string]bool{}
	for name := range webWrites {
		route, _, _ := strings.Cut(name, "#")
		known[route] = true
	}
	for name := range accountWrites() {
		route, _, _ := strings.Cut(name, "#")
		known[route] = true
	}
	addVehicleRoutes(known)
	for _, route := range moveRoutes {
		known[route] = true
	}
	for route := range withoutSession {
		known[route] = true
	}
	found := routes(t)
	for route, writes := range found {
		if writes && !known[route] {
			t.Errorf("%s can write, but no test ends its session before the write", route)
		}
	}
	for route := range known {
		if !found[route] {
			t.Errorf("%s does not exist", route)
		}
	}
}

// direct opens the database under test beside the server and reports whether it is PostgreSQL.
func direct(t *testing.T, dir string) (*sql.DB, bool) {
	t.Helper()
	driver, source := "sqlite", filepath.Join(dir, "packtrace.db")
	dsn := pgtest.DSN(t, dir)
	if dsn != "" {
		driver, source = "pgx", dsn
	}
	db, err := sql.Open(driver, source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, dsn != ""
}

// contents returns every row of the database, for both vehicles and including sessions and passwords.
func contents(t *testing.T, dir string) map[string][]string {
	t.Helper()
	db, postgres := direct(t, dir)
	defer func() { _ = db.Close() }()
	tables := "(SELECT name FROM sqlite_master WHERE type='table') t"
	if postgres {
		tables = "(SELECT tablename FROM pg_tables WHERE schemaname=current_schema()) t"
	}
	out := map[string][]string{}
	for _, row := range rowsOf(t, db, tables) {
		table := strings.Trim(row, `[]"`)
		out[table] = rowsOf(t, db, table)
	}
	return out
}

func rowsOf(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), "SELECT * FROM "+table)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		values, dest := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			dest[i] = &values[i]
		}
		if err = rows.Scan(dest...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%q", values))
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// trigger runs f when the server starts to read the form, which is after its first session check.
type trigger struct {
	io.Reader
	f func()
}

func (r *trigger) Read(p []byte) (int, error) {
	if r.f != nil {
		r.f()
		r.f = nil
	}
	return r.Reader.Read(p)
}

// interrupt runs f between the first session check and the write. A password request runs it after it has verified
// the current password, because an earlier change already fails there.
func interrupt(t *testing.T, req *http.Request, f func()) {
	t.Helper()
	if req.URL.Path != "/password" {
		req.Body = io.NopCloser(&trigger{req.Body, f})
		return
	}
	original := verifyPassword
	t.Cleanup(func() { verifyPassword = original })
	verifyPassword = func(hash, password string) bool {
		defer f()
		return original(hash, password)
	}
}

// revocations end the session of a request in two ways.
var revocations = map[string]func(*testing.T, *store.Store, *http.Request) func() error{
	"closed": func(t *testing.T, db *store.Store, r *http.Request) func() error {
		return func() error { return db.Lock(t.Context(), session(r)) }
	},
	"password changed": func(t *testing.T, db *store.Store, _ *http.Request) func() error {
		v, _ := store.VehicleFor(testVIN)
		code, hash := setupCode(t, db, testVIN), store.HashPassword("synthetic passphrase of the owner")
		return func() error {
			_, err := db.Enroll(t.Context(), v, code, hash, time.Now())
			return err
		}
	},
}

// ready returns an app with data of two vehicles and a request that prepare made for one of them.
func ready(t *testing.T, prepare func(*testing.T, http.Handler, *store.Store) *http.Request) (http.Handler,
	*store.Store, string, *http.Request) {
	t.Helper()
	dir := t.TempDir()
	db, err := openStore(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	h := New(db, false)
	neighbour := login(t, h, siblingVIN)
	check(t, h, uploadNamed(t, neighbour, neighbourName, fixture(t, startFile)), 303)
	entered(t, h, neighbour, minimal())
	return h, db, dir, prepare(t, h, db)
}

// A request that writes nothing could not show that the check of the session works.
func TestLiveSessionWrites(t *testing.T) {
	t.Parallel()
	for name, prepare := range webWrites {
		t.Run(name, func(t *testing.T) {
			h, _, dir, req := ready(t, prepare)
			before := contents(t, dir)
			check(t, h, req, 303)
			if reflect.DeepEqual(contents(t, dir), before) {
				t.Error("nothing changed")
			}
		})
	}
}

func TestEndedSessionChangesNothing(t *testing.T) {
	for name, prepare := range webWrites {
		for how, revocation := range revocations {
			t.Run(name+"/"+how, func(t *testing.T) {
				h, db, dir, req := ready(t, prepare)
				revoke := revocation(t, db, req)
				var before map[string][]string
				interrupt(t, req, func() {
					if err := revoke(); err != nil {
						t.Error(err)
					}
					before = contents(t, dir)
				})
				contains(t, check(t, h, req, 401).Body.String(), "Open the vehicle again")
				if before == nil {
					t.Fatal("the session did not end")
				}
				if got := contents(t, dir); !reflect.DeepEqual(got, before) {
					t.Errorf("got %v\nwant %v", got, before)
				}
			})
		}
	}
}
