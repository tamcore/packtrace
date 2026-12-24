package server

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/store"
)

// pausedBody tells when the server starts to read it, and waits then until open is closed.
type pausedBody struct {
	io.ReadCloser
	entered chan<- struct{}
	open    <-chan struct{}
	once    sync.Once
}

func (b *pausedBody) Read(p []byte) (int, error) {
	b.once.Do(func() { b.entered <- struct{}{}; <-b.open })
	return b.ReadCloser.Read(p)
}

type readerFunc func() (int, error)

func (f readerFunc) Read([]byte) (int, error) { return f() }

// roomy returns an app with a slot for every parallel upload of a test.
func roomy(t *testing.T) (http.Handler, *store.Store) {
	t.Helper()
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	a.uploads = &line{most: maxWaiting, mostVisitors: maxWaiting}
	return a.routes(), db
}

func noUploads(t *testing.T, a appServer, when string) {
	t.Helper()
	if a.uploads.total != 0 || a.uploads.visitors != 0 {
		t.Errorf("%s: %d uploads keep a slot, %d of visitors", when, a.uploads.total, a.uploads.visitors)
	}
}

// refusedUpload expects the answer of a full server. The client can show it only after it sent the complete body.
func refusedUpload(t *testing.T, h http.Handler, r *http.Request, want ...string) {
	t.Helper()
	body, c := r.Body, newClient(t, h)
	w, lines := c.send(r, http.StatusServiceUnavailable)
	contains(t, w.Body.String(), append(want, `role="alert"`)...)
	if cause := failed(t, c, w, lines, "WARN"); cause != string(overloadUpload) {
		t.Errorf("%s: cause %q", r.URL.Path, cause)
	}
	if n, _ := io.Copy(io.Discard, body); n != 0 {
		t.Errorf("%s: %d bytes of the body are left", r.URL.Path, n)
	}
}

func TestUploadsUseBoundedSlots(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	h, src := a.routes(), native(t).BRC()
	c := login(t, h, testVIN)
	entered, open, done := make(chan struct{}, 8), make(chan struct{}), make(chan int, 8)
	begin := func(r *http.Request) {
		t.Helper()
		r.Body = &pausedBody{ReadCloser: r.Body, entered: entered, open: open}
		go func() { done <- serve(h, r) }()
		receive(t, entered, 1, "uploads that the server reads")
	}
	const start, history, unsaved = `action="/drop"`, `action="/reports"`, "Nothing was saved"
	for range visitorUploads {
		begin(dropped(t, src))
	}
	refusedUpload(t, h, dropped(t, src), start, unsaved)
	refusedUpload(t, h, dropped(t, src, &http.Cookie{Name: cookieName, Value: "x"}), start, unsaved)
	for range uploadSlots - visitorUploads {
		begin(upload(t, c, src))
	}
	refusedUpload(t, h, upload(t, c, src), history, unsaved)
	refusedUpload(t, h, dropped(t, src, c), start, unsaved)
	check(t, h, visit("/", c), http.StatusOK)
	check(t, h, httptest.NewRequest("POST", "/reports", nil), http.StatusUnauthorized)
	close(open)
	for _, status := range receive(t, done, uploadSlots, "uploads with a slot") {
		if status != http.StatusSeeOther {
			t.Error("an upload with a slot got", status)
		}
	}
	noUploads(t, a, "at the end")
	if len(reports(t, db, testVIN)) != 1 {
		t.Error("the uploads with a slot are not saved once")
	}
	check(t, h, dropped(t, src), http.StatusSeeOther)
}

func TestUploadSlotIsFreeAfterEveryEnd(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	h := AccessLog(slog.New(slog.DiscardHandler), a.routes())
	c := login(t, h, testVIN)
	broken := func(read readerFunc) *http.Request {
		r := dropped(t, "x")
		r.Body = io.NopCloser(io.MultiReader(io.LimitReader(r.Body, 50), read))
		return r
	}
	for name, s := range map[string]struct {
		req    *http.Request
		status int
	}{
		"saved":        {upload(t, c, native(t).BRC()), 303},
		"waits":        {dropped(t, nativeFor(t, "").BRC()), 303},
		"no form":      {httptest.NewRequest("POST", dropPath, nil), 400},
		"unknown file": {upload(t, c, "x"), 422},
		"too large":    {dropped(t, strings.Repeat("x", limit)), 413},
		"disconnect":   {broken(func() (int, error) { return 0, io.ErrUnexpectedEOF }), 400},
		"panic":        {broken(func() (int, error) { panic("synthetic") }), 500},
	} {
		check(t, h, s.req, s.status)
		noUploads(t, a, name)
	}
}

// The analysis of an upload that waited needs a slot too. Without one, the upload must keep waiting.
func TestHeldUploadWaitsForASlot(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, twoPacks())
	h := a.routes()
	enroll(t, h, testVIN, setupCode(t, db, testVIN), password, 303)
	visitor, parkedID := parked(t, h, native(t).BRC())
	c := login(t, h, siblingVIN)
	id := asked(t, h, c, fixture(t, startFile))
	a.uploads.total, a.uploads.visitors = uploadSlots, visitorUploads
	const waits = "still waits"
	refusedUpload(t, h, claim(visitor, parkedID, secret(password)), waits, `action="/drop/open"`)
	refusedUpload(t, h, answer(c, id, saveAction, otherProfile), waits, `action="/import"`)
	if len(a.waiting.items) != 2 || a.uploads.total != uploadSlots {
		t.Fatal("lost an upload or a slot", len(a.waiting.items), a.uploads.total)
	}
	a.uploads.total, a.uploads.visitors = 0, 0
	check(t, h, claim(visitor, parkedID, secret(password)), 303)
	check(t, h, answer(c, id, saveAction, otherProfile), 303)
	noUploads(t, a, "at the end")
}

// pipes is a listener for connections in memory, which use the clock of synctest.
type pipes chan net.Conn

func (p pipes) Accept() (net.Conn, error) {
	if c, ok := <-p; ok {
		return c, nil
	}
	return nil, net.ErrClosed
}
func (p pipes) Close() error   { return nil }
func (p pipes) Addr() net.Addr { return &net.UnixAddr{} }

// connect starts a server and sends the beginning of a request to it.
func connect(t *testing.T, h http.Handler, begin string) net.Conn {
	t.Helper()
	conns, srv := make(pipes, 1), &http.Server{Handler: h}
	go func() { _ = srv.Serve(conns) }()
	client, server := net.Pipe()
	conns <- server
	t.Cleanup(func() {
		_ = client.Close()
		close(conns)
		_ = srv.Close()
		time.Sleep(time.Second) // the server ends a connection with a short delay
	})
	if _, err := io.WriteString(client, begin); err != nil {
		t.Fatal(err)
	}
	return client
}

const slowUpload = "POST /drop HTTP/1.1\r\nHost: x\r\nContent-Type: multipart/form-data; boundary=x\r\n" +
	"Content-Length: 100000\r\n\r\n--x\r\n"

func TestSlowClientLosesItsSlot(t *testing.T) {
	for name, c := range map[string]struct{ pause, limit time.Duration }{
		"silent": {time.Hour, stallTime}, "slow": {stallTime / 2, uploadTime},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := newApp(nil, false, battery.Shipped)
				start := time.Now()
				client := connect(t, a.routes(), slowUpload)
				go func() {
					for {
						select {
						case <-t.Context().Done():
							return
						case <-time.After(c.pause):
						}
						if _, err := client.Write([]byte("x")); err != nil {
							return
						}
					}
				}()
				synctest.Wait()
				if a.uploads.total != 1 {
					t.Fatal("the upload has no slot", a.uploads.total)
				}
				resp, err := http.ReadResponse(bufio.NewReader(client), nil)
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(resp.Body)
				if took := time.Since(start); resp.StatusCode != http.StatusRequestTimeout || took > c.limit+c.limit/10 {
					t.Errorf("%d after %s", resp.StatusCode, took)
				}
				contains(t, string(body), "took too long", "Nothing was saved")
				synctest.Wait()
				noUploads(t, a, name)
			})
		})
	}
}

// The limit is only for the body. The work after it can take longer, and its request must not end then.
func TestReadLimitEndsWithTheBody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		after := make(chan error, 1)
		connect(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			err := paced(w, r, func() error { return nil })
			time.Sleep(2 * uploadTime)
			after <- errors.Join(err, r.Context().Err())
		}), "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 3\r\n\r\nabc")
		if err := <-after; err != nil {
			t.Error(err)
		}
	})
}
