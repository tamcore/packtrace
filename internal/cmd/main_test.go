package cmd

import (
	"bytes"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/tamcore/packtrace/internal/pgtest"
)

// TestMain keeps the tests away from a database that the environment of the developer names.
func TestMain(m *testing.M) {
	for _, name := range []string{envURL, envFile, envAdminUser, envAdminPass} {
		if err := os.Unsetenv(name); err != nil {
			panic("cannot clear " + name)
		}
	}
	os.Exit(m.Run())
}

// count accepts connections and closes them at once.
func count(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var n atomic.Int64
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			_ = conn.Close()
		}
	}()
	return ln.Addr().String(), &n
}

// The test runs this package again, like a developer who has set up a real database.
func TestInheritedSettingsStayUnused(t *testing.T) {
	const inner = "PACKTRACE_TEST_INNER"
	if os.Getenv(inner) != "" {
		return
	}
	address, connections := count(t)
	inherited := "postgres://hidden:hidden@" + address + "/hidden?sslmode=disable"
	file := filepath.Join(t.TempDir(), "hidden")
	if err := os.WriteFile(file, []byte(inherited), 0600); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{envURL: inherited, envFile: file} {
		c := exec.CommandContext(t.Context(), os.Args[0], "-test.run=.", "-test.v")
		c.Env = append(os.Environ(), inner+"=1", pgtest.Env+"=", name+"="+value)
		out, err := c.CombinedOutput()
		if err != nil || !bytes.Contains(out, []byte("--- PASS: TestSetupCode")) {
			t.Error(name, "changes the tests", err)
		}
		if bytes.Contains(out, []byte("hidden")) || bytes.Contains(out, []byte(address)) {
			t.Error("the output shows", name)
		}
	}
	if n := connections.Load(); n != 0 {
		t.Error("connections to the inherited database", n)
	}
}
