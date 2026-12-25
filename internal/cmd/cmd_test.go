package cmd

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

const dataFlag, vinFlag, testVIN = "--data", "--vin", "TEST0000000000001"

func TestSetupCode(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	if got := setupCode([]string{dataFlag, dir, vinFlag, testVIN}, &out); got != 0 {
		t.Fatal(got)
	}
	if !strings.Contains(out.String(), "a new database in "+dir) {
		t.Error("no note about the new database", out.String())
	}
	var again bytes.Buffer
	if setupCode([]string{dataFlag, dir, vinFlag, testVIN}, &again) != 0 ||
		strings.Contains(again.String(), "new database") {
		t.Error("a note about an existing database", again.String())
	}
	out = again
	code := regexp.MustCompile(`[A-Z2-7]{4}(-[A-Z2-7]{4}){3}`).FindString(out.String())
	if code == "" || strings.Contains(out.String(), testVIN) {
		t.Fatal("unexpected output", out.String())
	}
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	v, _ := store.VehicleFor(testVIN)
	if _, err = db.Enroll(t.Context(), v, code, store.HashPassword("synthetic passphrase"), time.Now()); err != nil {
		t.Fatal("printed code does not enroll", err)
	}
	for _, args := range [][]string{{vinFlag, "bad"}, {dataFlag, dir}, {"--bogus"}, {vinFlag, testVIN, "x"}} {
		if setupCode(args, &out) != 2 {
			t.Errorf("accepted %v", args)
		}
	}
	if setupCode([]string{dataFlag, "/dev/null/x", vinFlag, testVIN}, &out) != 1 {
		t.Error("unusable data directory accepted")
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"unknown"}, {"serve", "extra"}} {
		if Run(args) != 2 {
			t.Errorf("accepted %v", args)
		}
	}
	if Run([]string{"version"}) != 0 {
		t.Error("version failed")
	}
}
