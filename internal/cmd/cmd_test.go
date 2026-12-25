package cmd

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

const dataFlag, vinFlag, testVIN = "--data", "--vin", "TEST0000000000001"

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"unknown"}, {"setup-code"}, {"serve", "extra"}, {"serve", "--access", "vin"}} {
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

// upload is a request that needs some time to send its file or to save it. It returns the error of the request on the
// server and the one in the browser.
func upload(t *testing.T, sending, saving time.Duration) (server, browser error) {
	t.Helper()
	client, conn := net.Pipe()
	ln := oneConn{conns: make(chan net.Conn, 1)}
	ln.conns <- conn
	handled, answered, stopped := make(chan error, 1), make(chan error, 1), make(chan error, 1)
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(
		func(_ http.ResponseWriter, r *http.Request) {
			_, err := io.ReadAll(r.Body)
			select {
			case <-r.Context().Done():
				err = errors.Join(err, r.Context().Err())
			case <-time.After(saving):
			}
			handled <- err
		})}
	ctx, stop := context.WithCancel(t.Context())
	go func() { stopped <- serve(ctx, srv, ln) }()
	if _, err := io.WriteString(client, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 1\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(sending)
		_, _ = io.WriteString(client, "x")
	}()
	go func() {
		_, err := http.ReadResponse(bufio.NewReader(client), nil)
		answered <- err
	}()
	synctest.Wait()
	begin := time.Now()
	stop()
	server, browser = <-handled, <-answered
	if err := <-stopped; (err == nil) != (server == nil) || time.Since(begin) >= grace {
		t.Error("the server ended after", time.Since(begin), err)
	}
	_ = client.Close()
	time.Sleep(sending)
	return server, browser
}

// grace is the time that Kubernetes waits after the stop, before it kills the process.
const grace = 30 * time.Second

func TestAStopWaitsForARunningUpload(t *testing.T) {
	for _, c := range []struct {
		sending, saving time.Duration
		finished        bool
	}{{24 * time.Second, 0, true}, {0, 24 * time.Second, true}, {time.Minute, 0, false}, {0, time.Minute, false}} {
		synctest.Test(t, func(t *testing.T) {
			server, browser := upload(t, c.sending, c.saving)
			if (server == nil) != c.finished || (browser == nil) != c.finished {
				t.Error("sending", c.sending, "saving", c.saving, "server:", server, "browser:", browser)
			}
		})
	}
}
