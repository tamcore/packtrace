// Package cmd wires command-line options to the HTTP server.
package cmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tamcore/packtrace/internal/server"
	"github.com/tamcore/packtrace/internal/store"
	"github.com/tamcore/packtrace/internal/version"
)

func Run(args []string) int {
	if len(args) == 1 && args[0] == "version" {
		fmt.Println(version.Version, version.Commit)
		return 0
	}
	if len(args) == 0 || args[0] != "serve" {
		fmt.Fprintln(os.Stderr, "usage: packtrace serve [--listen ADDRESS] [--data DIR] | version")
		return 2
	}
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("listen", "127.0.0.1:8080", "HTTP address")
	dir := fs.String("data", "data", "private report directory")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return 2
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	db, err := store.Open(*dir)
	if err != nil {
		log.Error("cannot open state directory")
		return 1
	}
	defer func() { _ = db.Close() }()
	srv := &http.Server{Addr: *addr, Handler: server.AccessLog(log, server.New(db)), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 90 * time.Second, WriteTimeout: 120 * time.Second, IdleTimeout: 60 * time.Second}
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
