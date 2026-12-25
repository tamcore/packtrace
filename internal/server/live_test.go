package server

import (
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/pgtest"
	"github.com/tamcore/packtrace/internal/store"
)

// webWrites has a valid request for every route that changes the stored data of a vehicle. A name after "#"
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
	"POST /drop": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		return dropped(t, native(t).BRC(), login(t, h, testVIN))
	},
	"POST /drop#new vehicle": func(t *testing.T, h http.Handler, _ *store.Store) *http.Request {
		return dropped(t, nativeFor(t, siblingVIN).BRC(), login(t, h, testVIN))
	},
}

// ownAccount is the reason for the routes in ownWrites.
const ownAccount = "needs the session of an account, see TestEndedSessionChangesNoAccount"

// adminOnly is the reason for the routes in adminRequests.
const adminOnly = "needs the session of an admin, see TestAdminRoutesNeedAnAdmin"

const passkeyOnly = "see TestStaleEnrollment and TestOnlyTheOwnerRevokesAPasskey"

// withoutSession lists the routes that need no session of a user, with the check that they have instead.
var withoutSession = map[string]string{
	"POST /sign-in":  "opens a session with the username and the password",
	"POST /sign-out": "ends its own session only",
	"POST /code":     "needs a one-time code, which it uses up in the same transaction",

	"POST /account/username": ownAccount,
	"POST /account/password": ownAccount,
	"POST /account/sign-out": ownAccount,

	"POST /account/passkeys/options":     passkeyOnly,
	"POST /account/passkeys":             passkeyOnly,
	"POST /account/passkeys/{id}/revoke": passkeyOnly,
	"POST /sign-in/passkey/options":      "writes nothing",
	"POST /sign-in/passkey":              "opens a session with a passkey",

	"POST /admin/accounts":               adminOnly,
	"POST /admin/accounts/{id}/code":     adminOnly,
	"POST /admin/accounts/{id}/username": adminOnly,
	"POST /admin/accounts/{id}/role":     adminOnly,
	"POST /admin/accounts/{id}/delete":   adminOnly,
	"POST /upload":                       "saves a new public report, which belongs to no session",
	"POST /upload/answer":                "saves a new public report, which belongs to no session",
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

// contents returns every row of the database, including sessions and passwords.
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
