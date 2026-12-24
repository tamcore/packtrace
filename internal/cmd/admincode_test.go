package cmd

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

func TestAdminCode(t *testing.T) {
	const first, second, person = "first.admin", "second.admin", "synthetic.user"
	dir, ctx := t.TempDir(), t.Context()
	run := func(want int, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if got := adminCode(append([]string{dataFlag, dir}, args...), &out, &out); got != want {
			t.Fatalf("%q: %d, want %d: %s", args, got, want, &out)
		}
		return out.String()
	}
	if text := run(1); !strings.Contains(text, "no admin") {
		t.Error(text)
	}
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err = db.CreateFirstAdmin(ctx, first, "synthetic passphrase", time.Now()); err != nil {
		t.Fatal(err)
	}
	who, hash, err := db.AccountCredential(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	token, err := db.SignIn(ctx, who, hash, false, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for login, role := range map[string]string{second: store.RoleAdmin, person: store.RoleUser} {
		if _, _, err = db.AddAccount(ctx, store.Acting{Token: token, Checked: hash}, login, role, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if text := run(0); text != first+"\n"+second+"\n" {
		t.Errorf("the list of admins: %q", text)
	}
	text := run(0, "--login", strings.ToUpper(first))
	code := regexp.MustCompile(`[A-Z2-7]{4}(-[A-Z2-7]{4}){3}`).FindString(text)
	if _, err = db.UseAccountCode(ctx, who, code, "hash", time.Now()); err != nil {
		t.Error("the printed code does not work", text, err)
	}
	unknown := run(1, "--login", "nobody")
	for _, login := range []string{person, "no login!", "a\x00b"} {
		if text = run(1, "--login", login); text != unknown || !strings.Contains(text, "no admin has this username") {
			t.Errorf("%q: %s", login, text)
		}
	}
	run(2, "extra")
	run(2, "--role", "admin")
}
