// Package cmd wires command-line options to the HTTP server and operator tasks.
package cmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tamcore/packtrace/internal/server"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/version"
)

const usage = "usage: packtrace serve [--listen ADDRESS] [--data DIR] [--secure-cookies] [--access vin|both|accounts]" +
	" | setup-code --vin VIN [--data DIR] | version\n" +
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
	case len(args) > 0 && args[0] == "setup-code":
		return setupCode(args[1:], os.Stdout)
	case len(args) > 0 && commands[args[0]] != nil:
		return commands[args[0]](args[1:], os.Stdout, os.Stderr)
	}
	fmt.Fprintln(os.Stderr, usage)
	return 2
}

// setupCode prints a one-time enrollment code. It also serves as operator recovery for a lost password.
func setupCode(args []string, out io.Writer) int {
	fs := flag.NewFlagSet("setup-code", flag.ContinueOnError)
	dir := fs.String("data", "data", "private report directory")
	vin := fs.String("vin", "", "vehicle identification number")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	v, ok := store.VehicleFor(*vin)
	if !ok {
		fmt.Fprintln(os.Stderr, "Enter a 17-character VIN without I, O or Q.")
		return 2
	}
	created := missing(*dir) // an operator can issue a code before the first start of the server
	db, err := openStore(*dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = db.Close() }()
	now := time.Now()
	code, err := db.IssueSetupCode(context.Background(), v, now)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot store setup code")
		return 1
	}
	_, err = fmt.Fprintf(out, "Setup code for VIN ending %s: %s\nValid once until %s. Older codes no longer work.\n",
		v.Suffix, code, now.Add(store.SetupTTL).UTC().Format(time.RFC3339))
	if err == nil && created {
		_, err = fmt.Fprintf(out, "This created a new database in %s. The code works only for a server with this --data.\n",
			absolute(*dir))
	}
	if err != nil {
		return 1
	}
	return 0
}

func runServer(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("listen", "127.0.0.1:8080", "HTTP address")
	dir := fs.String("data", "data", "private report directory")
	secure := fs.Bool("secure-cookies", false, "mark session cookies Secure behind a TLS terminator")
	mode := fs.String("access", string(server.ByVIN), "who can open reports: vin, both or accounts")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	access, ok := server.AccessFor(*mode)
	if !ok {
		fmt.Fprintln(os.Stderr, "--access needs vin, both or accounts")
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
	if err = prepareAccess(context.Background(), access, db, log); err != nil {
		log.Error(err.Error())
		return 1
	}
	srv := &http.Server{Handler: server.AccessLog(log, server.NewFor(access, db, *secure)),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 90 * time.Second,
		WriteTimeout: 120 * time.Second, IdleTimeout: 60 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Error("cannot listen", "error", err)
		return 1
	}
	log.Info("listening", "address", *addr, "version", version.Version, "storage", db.Name(), "access", access)
	if err = serve(ctx, srv, ln); err != nil {
		log.Error("server stopped", "error", err)
		return 1
	}
	return 0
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
