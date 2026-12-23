package store

import (
	"database/sql"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
)

func TestPasswordHash(t *testing.T) {
	a := HashPassword("correct horse battery")
	b := HashPassword("correct horse battery")
	if !strings.HasPrefix(a, "$argon2id$v=19$m=19456,t=2,p=1$") || a == b {
		t.Fatal("hash must be versioned and salted", a)
	}
	if !VerifyPassword(a, "correct horse battery") || VerifyPassword(a, "correct horse batterz") {
		t.Fatal("verification mismatch")
	}
	for _, bad := range []string{"", "plain", "$argon2i$v=19$m=8,t=1,p=1$AA$AA", "$argon2id$v=1$m=8,t=1,p=1$AA$AA",
		"$argon2id$v=19$m=x$AA$AA", "$argon2id$v=19$m=999999999,t=1,p=1$AA$AA", "$argon2id$v=19$m=8,t=1,p=1$!$AA",
		"$argon2id$v=19$m=8,t=1,p=1$AA$!", "$argon2id$v=19$m=8,t=1,p=1$AA$"} {
		if VerifyPassword(bad, "x") {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestEnrollment(t *testing.T) {
	ctx, db, now := t.Context(), openDB(t, t.TempDir()), time.Now()
	a, _ := VehicleFor("TEST0000000000001")
	b, _ := VehicleFor("TEST0000000010001")
	old, _ := db.Unlock(ctx, a, "", now)
	other, _ := db.Unlock(ctx, b, "", now)
	if _, err := db.Enroll(ctx, a, "AAAA-AAAA-AAAA-AAAA", HashPassword("x"), now); !errors.Is(err, ErrDenied) {
		t.Fatal("guessed code accepted", err)
	}
	code, err := db.IssueSetupCode(ctx, a, now)
	if err != nil || len(code) != 19 {
		t.Fatal(code, err)
	}
	if _, err = db.Enroll(ctx, b, code, HashPassword("x"), now); !errors.Is(err, ErrDenied) {
		t.Fatal("code accepted for VIN with the same suffix")
	}
	hash := HashPassword("first password")
	token, err := db.Enroll(ctx, a, " "+strings.ToLower(code)+" ", hash, now)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := db.Credential(ctx, a); got != hash {
		t.Fatal("credential not stored")
	}
	if got, _ := db.Credential(ctx, b); got != "" {
		t.Fatal("credential leaked to other VIN")
	}
	assertSessions(t, db, now, map[string]bool{old: false, token: true, other: true})
	if _, err = db.Enroll(ctx, a, code, hash, now); !errors.Is(err, ErrDenied) {
		t.Fatal("code reused")
	}
	if _, err = db.Unlock(ctx, a, "", now); !errors.Is(err, ErrDenied) {
		t.Fatal("VIN-only access to protected vehicle")
	}
	if _, err = db.Unlock(ctx, a, hash, now); err != nil {
		t.Fatal(err)
	}
}

func assertSessions(t *testing.T, db *Store, now time.Time, want map[string]bool) {
	t.Helper()
	for token, valid := range want {
		if _, err := db.Lookup(t.Context(), token, now); (err == nil) != valid {
			t.Errorf("session valid=%v, want %v", err == nil, valid)
		}
	}
}

func TestExpiredSetupCode(t *testing.T) {
	ctx, db, now := t.Context(), openDB(t, t.TempDir()), time.Now()
	a, _ := VehicleFor("TEST0000000000001")
	code, _ := db.IssueSetupCode(ctx, a, now)
	if _, err := db.Enroll(ctx, a, code, HashPassword("x"), now.Add(SetupTTL)); !errors.Is(err, ErrDenied) {
		t.Fatal("expired code accepted", err)
	}
	stale, _ := db.IssueSetupCode(ctx, a, now)
	fresh, _ := db.IssueSetupCode(ctx, a, now)
	if _, err := db.Enroll(ctx, a, stale, HashPassword("x"), now); !errors.Is(err, ErrDenied) {
		t.Fatal("replaced code accepted")
	}
	if _, err := db.Enroll(ctx, a, fresh, HashPassword("x"), now); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentEnrollment(t *testing.T) {
	ctx, db, now := t.Context(), openDB(t, t.TempDir()), time.Now()
	a, _ := VehicleFor("TEST0000000000001")
	code, _ := db.IssueSetupCode(ctx, a, now)
	hashes := []string{HashPassword("one"), HashPassword("two"), HashPassword("three"), HashPassword("four")}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var won []string
	for _, h := range hashes {
		wg.Go(func() {
			if _, err := db.Enroll(ctx, a, code, h, now); err == nil {
				mu.Lock()
				won = append(won, h)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if got, _ := db.Credential(ctx, a); len(won) != 1 || got != won[0] {
		t.Fatal("want exactly one enrollment", len(won))
	}
}

func TestSetPassword(t *testing.T) {
	ctx, db, now := t.Context(), openDB(t, t.TempDir()), time.Now()
	a, _ := VehicleFor("TEST0000000000001")
	code, _ := db.IssueSetupCode(ctx, a, now)
	first := HashPassword("first")
	before, _ := db.Enroll(ctx, a, code, first, now)
	if _, err := db.SetPassword(ctx, a, HashPassword("first"), "", now); !errors.Is(err, ErrDenied) {
		t.Fatal("stale credential accepted")
	}
	second := HashPassword("second")
	changed, err := db.SetPassword(ctx, a, first, second, now)
	if err != nil {
		t.Fatal(err)
	}
	assertSessions(t, db, now, map[string]bool{before: false, changed: true})
	removed, err := db.SetPassword(ctx, a, second, "", now)
	if err != nil {
		t.Fatal(err)
	}
	assertSessions(t, db, now, map[string]bool{changed: false, removed: true})
	if got, _ := db.Credential(ctx, a); got != "" {
		t.Fatal("password not removed")
	}
	if _, err = db.Unlock(ctx, a, "", now); err != nil {
		t.Fatal("unprotected access not restored", err)
	}
}

func TestUpgradeFromOriginalSchema(t *testing.T) {
	dir := t.TempDir()
	dsn := url.URL{Scheme: "file", Path: filepath.Join(dir, "packtrace.db")}
	raw, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = raw.Exec(migrations[0]); err != nil {
		t.Fatal(err)
	}
	a, _ := VehicleFor("TEST0000000000001")
	id, err := (&Store{raw}).Save(t.Context(), a, time.Unix(42, 0), battery.Report{Kind: "Drive"}, []string{"x"})
	if err != nil || raw.Close() != nil {
		t.Fatal(err)
	}
	db := openDB(t, dir)
	var version int
	if err = db.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != len(migrations) {
		t.Fatal(version, err)
	}
	if _, _, err = db.Get(t.Context(), a, id, true); err != nil {
		t.Fatal("history lost", err)
	}
	if _, err = db.Unlock(t.Context(), a, "", time.Now()); err != nil {
		t.Fatal("upgraded vehicle must stay unprotected", err)
	}
	if _, err = db.db.Exec("PRAGMA user_version=99"); err != nil || db.Close() != nil {
		t.Fatal(err)
	}
	if _, err = Open(dir); err == nil {
		t.Fatal("newer schema accepted")
	}
}

func TestSetPasswordInvalidatesSetupCodes(t *testing.T) {
	for _, removal := range []bool{false, true} {
		ctx, db, now := t.Context(), openDB(t, t.TempDir()), time.Now()
		a, _ := VehicleFor("TEST0000000000001")
		b, _ := VehicleFor("TEST0000000010001")
		first := HashPassword("first")
		code, _ := db.IssueSetupCode(ctx, a, now)
		if _, err := db.Enroll(ctx, a, code, first, now); err != nil {
			t.Fatal(err)
		}
		pending, _ := db.IssueSetupCode(ctx, a, now)
		other, _ := db.IssueSetupCode(ctx, b, now)
		if _, err := db.SetPassword(ctx, a, HashPassword("wrong"), "", now); !errors.Is(err, ErrDenied) {
			t.Fatal("wrong credential accepted", err)
		}
		if ok, err := db.SetupCodeValid(ctx, a, pending, now); !ok || err != nil {
			t.Fatal("failed change consumed setup code", err)
		}
		next := map[bool]string{false: HashPassword("second"), true: ""}[removal]
		if _, err := db.SetPassword(ctx, a, first, next, now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Enroll(ctx, a, pending, HashPassword("x"), now); !errors.Is(err, ErrDenied) {
			t.Fatalf("removal=%v: setup code survived password change", removal)
		}
		if ok, err := db.SetupCodeValid(ctx, b, other, now); !ok || err != nil {
			t.Fatal("setup code of other vehicle removed", err)
		}
	}
}
