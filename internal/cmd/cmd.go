// Package cmd wires command-line options to the HTTP server and operator tasks.
package cmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/tamcore/packtrace/internal/server"
	"github.com/tamcore/packtrace/internal/version"
)

const usage = "usage: packtrace serve [--listen ADDRESS] [--data DIR] [--secure-cookies]" +
	" [--passkey-origin ORIGIN] | version\n" +
	"operator: stats | retention --older-than AGE [--yes] | backup --out FILE | restore --from FILE [--yes]" +
	" | copy-to-postgres [--yes] | admin-code [--login NAME]" +
	" | delete --vin VIN [--report ID [--scope report|sources] [--yes] | --scope preference|tests [--yes]]"

func Run(args []string) int {
	switch {
	case len(args) == 1 && args[0] == "version":
		fmt.Println(version.Version, version.Commit)
		return 0
	case len(args) > 0 && args[0] == "serve":
		return runServer(args[1:])
	case len(args) > 0 && commands[args[0]] != nil:
		return commands[args[0]](args[1:], os.Stdout, os.Stderr)
	}
	fmt.Fprintln(os.Stderr, usage)
	return 2
}

func runServer(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("listen", "127.0.0.1:8080", "HTTP address")
	dir := fs.String("data", "data", "private report directory")
	origin := fs.String("passkey-origin", "",
		"public HTTPS address for passkeys, for example https://packtrace.example.test; implies --secure-cookies")
	secure := fs.Bool("secure-cookies", false, "mark session cookies Secure behind a TLS terminator")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	keys, err := passkeys(*origin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "--passkey-origin:", err)
		return 2
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)
	db, err := openStore(*dir)
	if err != nil {
		log.Error(err.Error())
		return 1
	}
	defer func() { _ = db.Close() }()
	if err = prepareAccess(context.Background(), db, log); err != nil {
		log.Error(err.Error())
		return 1
	}
	srv := &http.Server{Handler: server.AccessLog(log, server.NewWithPasskeys(db, *secure, keys)),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 90 * time.Second,
		WriteTimeout: 120 * time.Second, IdleTimeout: 60 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Error("cannot listen", "error", err)
		return 1
	}
	log.Info("listening", "address", *addr, "version", version.Version, "storage", db.Name())
	if err = serve(ctx, srv, ln); err != nil {
		log.Error("server stopped", "error", err)
		return 1
	}
	return 0
}

// passkeys returns nothing without an origin.
func passkeys(origin string) (*webauthn.WebAuthn, error) {
	if origin == "" {
		return nil, nil
	}
	return server.Passkeys(origin)
}

// shutdownWait is for running uploads. It ends before the 30 seconds that Kubernetes waits by default.
const shutdownWait = 25 * time.Second

func serve(ctx context.Context, srv *http.Server, ln net.Listener) error {
	result := make(chan error, 1)
	go func() { result <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		deadline, cancel := context.WithTimeout(context.Background(), shutdownWait)
		defer cancel()
		err := srv.Shutdown(deadline)
		if err != nil {
			err = errors.Join(err, srv.Close()) // Shutdown leaves the running requests open
		}
		return err
	case err := <-result:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
