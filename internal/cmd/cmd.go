// Package cmd wires command-line options to the HTTP server and operator tasks.
package cmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tamcore/packtrace/internal/battery"
	"github.com/tamcore/packtrace/internal/server"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/version"
)

const usage = "usage: packtrace serve [--listen ADDRESS] [--data DIR] [--secure-cookies] [--reference-* ...]" +
	" | setup-code --vin VIN [--data DIR] | version\n" +
	"operator: stats | retention --older-than AGE [--yes] | backup --out FILE | restore --from FILE [--yes]" +
	" | delete --vin VIN [--report ID [--scope report|sources] [--yes]]"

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
	db, err := store.Open(*dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot open state directory")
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
	if err != nil {
		return 1
	}
	return 0
}

// referenceFlags registers the optional new-pack reference. Without it, reports show no benchmark.
func referenceFlags(fs *flag.FlagSet) func() (*battery.Reference, error) {
	name := fs.String("reference-name", "", "new-pack reference name, for example the pack variant")
	source := fs.String("reference-source", "", "attribution of the reference figures")
	usable := fs.Float64("reference-usable-kwh", 0, "usable energy of the new pack in kWh")
	gross := fs.Float64("reference-gross-kwh", 0, "optional gross energy of the new pack in kWh")
	return func() (*battery.Reference, error) { return battery.NewReference(*name, *source, *usable, *gross) }
}

func runServer(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("listen", "127.0.0.1:8080", "HTTP address")
	dir := fs.String("data", "data", "private report directory")
	secure := fs.Bool("secure-cookies", false, "mark session cookies Secure behind a TLS terminator")
	ref := referenceFlags(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	reference, err := ref()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)
	db, err := store.Open(*dir)
	if err != nil {
		log.Error("cannot open state directory")
		return 1
	}
	defer func() { _ = db.Close() }()
	srv := &http.Server{Addr: *addr, Handler: server.AccessLog(log, server.New(db, *secure, reference)),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 90 * time.Second,
		WriteTimeout: 120 * time.Second, IdleTimeout: 60 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Info("listening", "address", *addr, "version", version.Version)
	if err = serve(ctx, srv); err != nil {
		log.Error("server stopped", "error", err)
		return 1
	}
	return 0
}

func serve(ctx context.Context, srv *http.Server) error {
	result := make(chan error, 1)
	go func() { result <- srv.ListenAndServe() }()
	select {
	case <-ctx.Done():
		deadline, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(deadline)
	case err := <-result:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
