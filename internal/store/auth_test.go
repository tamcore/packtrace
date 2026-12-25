package store

import (
	"strings"
	"testing"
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
