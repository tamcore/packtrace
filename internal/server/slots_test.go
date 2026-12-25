package server

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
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
	return garageOf(t, db, a.routes()), db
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
	h, src := garageOf(t, db, a.routes()), native(t).BRC()
	c := login(t, h, testVIN)
	entered, open, done := make(chan struct{}, 8), make(chan struct{}), make(chan int, 8)
	begin := func(r *http.Request) {
		t.Helper()
		r.Body = &pausedBody{ReadCloser: r.Body, entered: entered, open: open}
		go func() { done <- serve(h, r) }()
		receive(t, entered, 1, "uploads that the server reads")
	}
	const start, mine, history = `action="/upload"`, `action="/drop"`, `/reports" method="post"`
	const unsaved = "Nothing was saved"
	for range visitorUploads {
		begin(public(t, src))
	}
	refusedUpload(t, h, public(t, src), start, unsaved)
	for range uploadSlots - visitorUploads {
		begin(upload(t, c, src))
	}
	refusedUpload(t, h, upload(t, c, src), history, unsaved)
	refusedUpload(t, h, dropped(t, src, c), mine, unsaved)
	check(t, h, visit("/", c), http.StatusOK)
	check(t, h, dropped(t, src), http.StatusUnauthorized)
	close(open)
	for _, status := range receive(t, done, uploadSlots, "uploads with a slot") {
		if status != http.StatusSeeOther {
			t.Error("an upload with a slot got", status)
		}
	}
	noUploads(t, a, "at the end")
	if len(reports(t, db, testVIN)) != 1 || filed(t, db) != visitorUploads {
		t.Error("the uploads with a slot are not saved once")
	}
	check(t, h, dropped(t, src, c), http.StatusSeeOther)
}

func TestUploadSlotIsFreeAfterEveryEnd(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	h := AccessLog(slog.New(slog.DiscardHandler), garageOf(t, db, a.routes()))
	c := login(t, h, testVIN)
	visitors := func(src string) *http.Request { return public(t, src) }
	for who, send := range map[string]func(string) *http.Request{"visitor": visitors,
		"account": func(src string) *http.Request { return dropped(t, src, c) }} {
		broken := func(read readerFunc) *http.Request {
			r := send("x")
			r.Body = io.NopCloser(io.MultiReader(io.LimitReader(r.Body, 50), read))
			return r
		}
		incomplete := send("x")
		incomplete.Header.Del("Content-Type")
		for name, s := range map[string]struct {
			req    *http.Request
			status int
		}{
			"saved":        {send(native(t).BRC()), 303},
			"waits":        {send(otherModel(t)), 303},
			"no form":      {incomplete, 400},
			"unknown file": {send("x"), 422},
			"too large":    {send(strings.Repeat("x", limit)), 413},
			"disconnect":   {broken(func() (int, error) { return 0, io.ErrUnexpectedEOF }), 400},
			"panic":        {broken(func() (int, error) { panic("synthetic") }), 500},
		} {
			check(t, h, s.req, s.status)
			noUploads(t, a, who+" "+name)
		}
	}
}

// The analysis of an upload that waited needs a slot too. Without one, the upload must keep waiting.
func TestHeldUploadWaitsForASlot(t *testing.T) {
	_, db := app(t)
	a := newApp(db, false, battery.Shipped)
	h := garageOf(t, db, a.routes())
	browser, publicID := askedPublic(t, h, otherModel(t))
	c := login(t, h, siblingVIN)
	id := asked(t, h, c, strings.Replace(otherModel(t), testVIN, siblingVIN, 1))
	a.uploads.total, a.uploads.visitors = uploadSlots, visitorUploads
	const waits = "still waits"
	refusedUpload(t, h, publicAnswer(browser, publicID, saveAction, defaultProfile), waits, `action="/upload/answer"`)
	refusedUpload(t, h, answer(c, id, saveAction, defaultProfile), waits, `action="/import"`)
	if len(a.waiting.items) != 2 || a.uploads.total != uploadSlots {
		t.Fatal("lost an upload or a slot", len(a.waiting.items), a.uploads.total)
	}
	a.uploads.total, a.uploads.visitors = 0, 0
	check(t, h, publicAnswer(browser, publicID, saveAction, defaultProfile), 303)
	check(t, h, answer(c, id, saveAction, defaultProfile), 303)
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

const (
	slowBody   = "Content-Type: multipart/form-data; boundary=x\r\nContent-Length: 100000\r\n\r\n--x\r\n"
	slowUpload = "POST /upload HTTP/1.1\r\nHost: x\r\n" + slowBody
)

// drip sends one byte after every pause, until the server ends the connection.
func drip(t *testing.T, client net.Conn, pause time.Duration) {
	go func() {
		for {
			select {
			case <-t.Context().Done():
				return
			case <-time.After(pause):
			}
			if _, err := client.Write([]byte("x")); err != nil {
				return
			}
		}
	}()
}

func TestSlowClientLosesItsSlot(t *testing.T) {
	for name, c := range map[string]struct{ pause, limit time.Duration }{
		"silent": {time.Hour, stallTime}, "slow": {stallTime / 2, uploadTime},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := newApp(nil, false, battery.Shipped)
				start := time.Now()
				client := connect(t, a.routes(), slowUpload)
				drip(t, client, c.pause)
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

// An expired read deadline cancels the context of the request, so the answer must not need the store.
func TestSlowUploadToAVehicle(t *testing.T) {
	for name, c := range map[string]struct {
		pause, limit time.Duration
		status       int
		refused, end bool
	}{
		"silent":                  {pause: time.Hour, limit: stallTime, status: http.StatusRequestTimeout},
		"slow":                    {pause: stallTime / 2, limit: uploadTime, status: http.StatusRequestTimeout},
		"refused and silent":      {time.Hour, stallTime, http.StatusServiceUnavailable, true, false},
		"refused and slow":        {stallTime / 2, uploadTime, http.StatusServiceUnavailable, true, false},
		"silent, session ends":    {time.Hour, stallTime, http.StatusRequestTimeout, false, true},
		"refused, session ends":   {time.Hour, stallTime, http.StatusServiceUnavailable, true, true},
		"slow until session ends": {stallTime / 2, uploadTime, http.StatusRequestTimeout, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			synctest.Test(t, func(t *testing.T) {
				time.Sleep(time.Until(now)) // the clock of synctest starts in 2000
				_, db := app(t)
				a := newApp(db, false, battery.Shipped)
				g := garageOf(t, db, a.routes())
				h, session := newClient(t, g), login(t, g, testVIN)
				if c.refused {
					a.uploads.total = uploadSlots
				}
				start := time.Now()
				client := connect(t, h.h, "POST /reports HTTP/1.1\r\nHost: x\r\nCookie: "+session.String()+"\r\n"+slowBody)
				drip(t, client, c.pause)
				synctest.Wait()
				if c.end {
					check(t, g, post("/sign-out", nil, session), http.StatusSeeOther)
				}
				body := lateAnswer(t, client, c.status)
				if took := time.Since(start); took > c.limit+c.limit/10 {
					t.Error("the answer came after", took)
				}
				if strings.Contains(body, "ending") || strings.Contains(body, binding(visit("/", session))) {
					t.Error("the answer shows the vehicle", body)
				}
				synctest.Wait()
				lateLog(t, h, c.status)
				if c.refused {
					a.uploads.total -= uploadSlots
				}
				noUploads(t, a, name)
				if n := len(reports(t, db, testVIN)); n != 0 {
					t.Error("saved reports:", n)
				}
				want := http.StatusSeeOther
				if c.end {
					want = http.StatusUnauthorized
				}
				check(t, g, upload(t, session, native(t).BRC()), want)
			})
		})
	}
}

func lateAnswer(t *testing.T, client net.Conn, status int) string {
	t.Helper()
	resp, err := http.ReadResponse(bufio.NewReader(client), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != status {
		t.Errorf("status %d, want %d, %v", resp.StatusCode, status, err)
	}
	contains(t, string(body), "Nothing was saved")
	return string(body)
}

// lateLog expects the promised status, and an error line only for the overload.
func lateLog(t *testing.T, c *client, status int) {
	t.Helper()
	lines := logged(t, c.log)
	if got := lines[len(lines)-1]["status"]; got != float64(status) {
		t.Errorf("logged status %v, want %d", got, status)
	}
	if status == http.StatusRequestTimeout && len(lines) == 1 {
		return
	}
	if len(lines) != 2 || lines[0]["cause"] != string(overloadUpload) || lines[0]["level"] != "WARN" {
		t.Error("log", lines)
	}
}

func TestAccountSessionHasTheSlotOfASession(t *testing.T) {
	s := accountSite(t)
	person := signIn(t, s.h, ownLogin)
	s.a.uploads.total, s.a.uploads.visitors = visitorUploads, visitorUploads
	refusedUpload(t, s.h, public(t, native(t).BRC()))
	check(t, s.h, dropped(t, native(t).BRC(), person), http.StatusSeeOther)
	if s.a.uploads.total != visitorUploads {
		t.Error("slots in use:", s.a.uploads.total)
	}
}

func TestSlowUploadOfAnAccount(t *testing.T) {
	for name, c := range map[string]struct {
		status       int
		refused, end bool
	}{
		"in a slot":             {status: http.StatusRequestTimeout},
		"refused":               {http.StatusServiceUnavailable, true, false},
		"session ends":          {http.StatusRequestTimeout, false, true},
		"refused, session ends": {http.StatusServiceUnavailable, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			synctest.Test(t, func(t *testing.T) {
				time.Sleep(time.Until(now)) // the clock of synctest starts in 2000
				s := accountSite(t)
				h, person := newClient(t, s.h), signIn(t, s.h, ownLogin)
				if c.refused {
					s.a.uploads.total = uploadSlots
				}
				client := connect(t, h.h, "POST /drop HTTP/1.1\r\nHost: x\r\nCookie: "+person.String()+"\r\n"+slowBody)
				synctest.Wait()
				if !c.refused && (s.a.uploads.total != 1 || s.a.uploads.visitors != 0) {
					t.Error("the upload has the slot of a visitor")
				}
				if c.end {
					if err := s.db.SignOut(t.Context(), person.Value); err != nil {
						t.Error(err)
					}
				}
				lacks(t, lateAnswer(t, client, c.status), ownLogin, "Sign out")
				synctest.Wait()
				lateLog(t, h, c.status)
				if c.refused {
					s.a.uploads.total -= uploadSlots
				}
				noUploads(t, s.a, name)
				if n := len(rowsOf(t, s.raw, "reports")); n != 0 {
					t.Error("saved reports:", n)
				}
				published(t, s.h, native(t).BRC())
			})
		})
	}
}
