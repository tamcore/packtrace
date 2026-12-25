package cmd

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/pgtest"
	"github.com/tamcore/packtrace/internal/server"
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
func start(t *testing.T, access server.Access, db *store.Store) (string, error) {
	t.Helper()
	var log bytes.Buffer
	err := prepareAccess(t.Context(), access, db, slog.New(slog.NewJSONHandler(&log, nil)))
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
	for _, access := range []server.Access{server.ByBoth, server.ByAccount} {
		db := openAccess(t)
		for range 2 {
			log, err := start(t, access, db)
			if err != nil || !admits(t, db, builtIn, builtIn) || admits(t, db, adminName, adminPass) {
				t.Error(access, "the default does not work", err)
			}
			if strings.Count(log, "\n") != 1 || !strings.Contains(log, `"level":"WARN"`) ||
				!strings.Contains(log, "default password") || strings.Contains(log, builtIn) {
				t.Error(access, "want one warning at each start, without a login or password:", log)
			}
		}
	}
}

func TestOnlyTheFirstStartUsesTheVariables(t *testing.T) {
	for _, access := range []server.Access{server.ByBoth, server.ByAccount} {
		db := openAccess(t)
		setAdmin(t, adminName, adminPass)
		for _, later := range [][2]string{{adminName, adminPass}, {"another", adminPass + " 2"}, {"", ""}, {"!", "x"}} {
			log, err := start(t, access, db)
			if err != nil || log != "" || !admits(t, db, adminName, adminPass) || admits(t, db, builtIn, builtIn) {
				t.Error(access, "only the values of the first start must work", err, log)
			}
			setAdmin(t, later[0], later[1])
		}
		if log, err := start(t, access, db); err != nil || log != "" {
			t.Error(access, "invalid variables stop a later start", err, log)
		}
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
			log, err := start(t, server.ByBoth, db)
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

// A file in a Secret often ends with a line break, and no sign-in form can send one.
func TestLineBreakAfterThePasswordDoesNotCount(t *testing.T) {
	db := openAccess(t)
	setAdmin(t, adminName, adminPass+"\r\n")
	if _, err := start(t, server.ByAccount, db); err != nil || !admits(t, db, adminName, adminPass) {
		t.Error("the admin cannot sign in", err)
	}
}

func TestAccessByVINCreatesNoAccount(t *testing.T) {
	db := openAccess(t)
	setAdmin(t, "!", "")
	if log, err := start(t, server.ByVIN, db); err != nil || log != "" || admits(t, db, builtIn, builtIn) {
		t.Error("uses accounts", err, log)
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

func TestServeChecksTheAccessBeforeItListens(t *testing.T) {
	const listens = `"msg":"cannot listen"` // after all checks
	setAdmin(t, adminName, "")
	for _, args := range [][]string{nil, {"--access", "vin"}} {
		if code, log := served(t, args...); code != 1 || !strings.Contains(log, listens) {
			t.Error(args, "must ignore the variables", code, log)
		}
	}
	for _, access := range []string{"both", "accounts"} {
		if code, log := served(t, "--access", access); code != 1 || strings.Contains(log, listens) ||
			!strings.Contains(log, envAdminPass) {
			t.Error(access, "must stop at the invalid variables", code, log)
		}
	}
	for _, access := range []string{"", "all"} {
		if code, _ := served(t, "--access", access); code != 2 {
			t.Errorf("accepted %q", access)
		}
	}
}
