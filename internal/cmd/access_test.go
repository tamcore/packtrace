package cmd

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/pgtest"
	"github.com/tamcore/packtrace/internal/store"
)

const (
	adminName, adminPass = "synthetic.chief", "synthetic passphrase of the admin"
	builtIn              = "admin" // the default login and password
)

func openAccess(t *testing.T) *store.Store {
	t.Helper()
	dir := t.TempDir()
	if dsn := pgtest.DSN(t, dir); dsn != "" {
		t.Setenv(envURL, dsn)
	}
	db, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// start returns the log of a start and its error.
func start(t *testing.T, db *store.Store) (string, error) {
	t.Helper()
	var log bytes.Buffer
	err := prepareAccess(t.Context(), db, slog.New(slog.NewJSONHandler(&log, nil)))
	return log.String(), err
}

// admits reports whether the login and the password open a session of an admin.
func admits(t *testing.T, db *store.Store, login, password string) bool {
	t.Helper()
	a, hash, err := db.AccountCredential(t.Context(), login)
	if err != nil {
		t.Fatal(err)
	}
	if !store.VerifyPassword(hash, password) {
		return false
	}
	_, err = db.SignIn(t.Context(), a, hash, false, time.Now())
	return err == nil && a.Role == store.RoleAdmin
}

func setAdmin(t *testing.T, login, password string) {
	t.Helper()
	t.Setenv(envAdminUser, login)
	t.Setenv(envAdminPass, password)
}

func TestFirstStartWithTheDefault(t *testing.T) {
	db := openAccess(t)
	for range 2 {
		log, err := start(t, db)
		if err != nil || !admits(t, db, builtIn, builtIn) || admits(t, db, adminName, adminPass) {
			t.Error("the default does not work", err)
		}
		if strings.Count(log, "\n") != 1 || !strings.Contains(log, `"level":"WARN"`) ||
			!strings.Contains(log, "default password") || strings.Contains(log, builtIn) {
			t.Error("want one warning at each start, without a login or password:", log)
		}
	}
}

func TestOnlyTheFirstStartUsesTheVariables(t *testing.T) {
	db := openAccess(t)
	setAdmin(t, adminName, adminPass)
	for _, later := range [][2]string{{adminName, adminPass}, {"another", adminPass + " 2"}, {"", ""}, {"!", "x"}} {
		log, err := start(t, db)
		if err != nil || log != "" || !admits(t, db, adminName, adminPass) || admits(t, db, builtIn, builtIn) {
			t.Error("only the values of the first start must work", err, log)
		}
		setAdmin(t, later[0], later[1])
	}
	if log, err := start(t, db); err != nil || log != "" {
		t.Error("invalid variables stop a later start", err, log)
	}
}

func TestInvalidVariablesStopTheFirstStart(t *testing.T) {
	const canary = "canary"
	for name, set := range map[string]map[string]string{
		"only the login":    {envAdminUser: adminName},
		"only the password": {envAdminPass: adminPass},
		"empty password":    {envAdminUser: adminName, envAdminPass: ""},
		"both empty":        {envAdminUser: "", envAdminPass: ""},
		"short password":    {envAdminUser: adminName, envAdminPass: canary},
		"wrong login":       {envAdminUser: canary + " login", envAdminPass: adminPass},
		"the default":       {envAdminUser: builtIn, envAdminPass: builtIn},
	} {
		t.Run(name, func(t *testing.T) {
			db := openAccess(t)
			for k, v := range set {
				t.Setenv(k, v)
			}
			log, err := start(t, db)
			if err == nil || !strings.Contains(err.Error(), envAdminUser) || !strings.Contains(err.Error(), envAdminPass) {
				t.Fatal("the message must name the variables:", err)
			}
			for _, value := range []string{adminName, adminPass, canary, builtIn} {
				if strings.Contains(err.Error()+log, value) {
					t.Errorf("the message contains %q", value)
				}
			}
			if admits(t, db, builtIn, builtIn) || admits(t, db, adminName, adminPass) {
				t.Error("created an account")
			}
		})
	}
}

// oldHistory saves a report like a version without accounts, and returns a check that it is unchanged.
func oldHistory(t *testing.T, db *store.Store) func() {
	t.Helper()
	const export = "synthetic"
	v, _ := store.VehicleFor(vinA)
	p, err := battery.Shipped.Apply(battery.Shipped.Default, battery.ByDefault)
	if err != nil {
		t.Fatal(err)
	}
	id, err := db.Save(t.Context(), v, time.Now(), battery.Report{}, p, []string{export}, "")
	if err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, raw, err := db.Get(t.Context(), v, id, true); err != nil || raw[0] != export {
			t.Error("the report changed", err)
		}
	}
}

func TestReportsWithoutAnAccountNeedAnOwnAdmin(t *testing.T) {
	db := openAccess(t)
	unchanged := oldHistory(t, db)
	for range 2 {
		log, err := start(t, db)
		if err == nil || !strings.Contains(err.Error(), envAdminPass) || !strings.Contains(err.Error(), "no account") ||
			strings.Contains(err.Error()+log, vinA) || admits(t, db, builtIn, builtIn) {
			t.Fatal("must refuse the default password", err, log)
		}
		unchanged()
	}
	for _, login := range []string{adminName, "another"} { // the second start changes nothing
		setAdmin(t, login, adminPass)
		if log, err := start(t, db); err != nil || log != "" || !admits(t, db, adminName, adminPass) ||
			admits(t, db, "another", adminPass) {
			t.Fatal("only the first own admin can sign in", err, log)
		}
		unchanged()
	}
}

// A file in a Secret often ends with a line break, and no sign-in form can send one.
func TestLineBreakAfterThePasswordDoesNotCount(t *testing.T) {
	db := openAccess(t)
	setAdmin(t, adminName, adminPass+"\r\n")
	if _, err := start(t, db); err != nil || !admits(t, db, adminName, adminPass) {
		t.Error("the admin cannot sign in", err)
	}
}

// served returns the exit code and the log of a server that cannot listen on its address.
func served(t *testing.T, more ...string) (int, string) {
	t.Helper()
	out, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer func(original *os.File) { os.Stdout = original }(os.Stdout)
	os.Stdout = out
	code := runServer(append([]string{dataFlag, t.TempDir(), "--listen", "127.0.0.1:-1"}, more...))
	log, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	return code, string(log)
}

func TestServeChecksTheVariablesBeforeItListens(t *testing.T) {
	const listens = `"msg":"cannot listen"` // after all checks
	setAdmin(t, adminName, "")
	if code, log := served(t); code != 1 || strings.Contains(log, listens) || !strings.Contains(log, envAdminPass) {
		t.Error("must stop at the invalid variables", code, log)
	}
	setAdmin(t, adminName, adminPass)
	if code, log := served(t); code != 1 || !strings.Contains(log, listens) {
		t.Error("must accept the variables", code, log)
	}
}

func TestServeChecksThePasskeyOrigin(t *testing.T) {
	const flag = "--passkey-origin"
	code, log := served(t, flag, "https://packtrace.example.test")
	if code != 1 || !strings.Contains(log, "cannot listen") {
		t.Error("refused a valid origin", code, log)
	}
	for _, origin := range []string{"http://packtrace.example.test", "https://192.0.2.1", "https://a.example.test/x"} {
		if code, log := served(t, flag, origin); code != 2 || log != "" {
			t.Error("accepted", origin, code, log)
		}
	}
}
