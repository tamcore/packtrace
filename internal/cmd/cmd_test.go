package cmd

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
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

// oneConn is a listener with one connection in memory, because a test with a simulated clock cannot wait for a socket.
type oneConn struct {
	net.Listener
	conns chan net.Conn
}

func (l oneConn) Accept() (net.Conn, error) {
	if c, ok := <-l.conns; ok {
		return c, nil
	}
	return nil, net.ErrClosed
}

func (l oneConn) Close() error {
	close(l.conns)
	return nil
}

// Kubernetes kills the process 30 seconds after the stop.
func TestAStopWaitsForARunningUpload(t *testing.T) {
	const grace = 30 * time.Second
	for upload, finished := range map[time.Duration]bool{24 * time.Second: true, time.Minute: false} {
		synctest.Test(t, func(t *testing.T) {
			browser, conn := net.Pipe()
			ln := oneConn{conns: make(chan net.Conn, 1)}
			ln.conns <- conn
			srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(
				func(http.ResponseWriter, *http.Request) { time.Sleep(upload) })}
			ctx, stop := context.WithCancel(t.Context())
			result := make(chan error, 1)
			go func() { result <- serve(ctx, srv, ln) }()
			if _, err := io.WriteString(browser, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 0\r\n\r\n"); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			begin := time.Now()
			stop()
			go func() { _, _ = http.ReadResponse(bufio.NewReader(browser), nil) }()
			if err := <-result; (err == nil) != finished || time.Since(begin) >= grace {
				t.Error("upload of", upload, "ended after", time.Since(begin), err)
			}
			time.Sleep(upload)
			_ = browser.Close()
		})
	}
}
