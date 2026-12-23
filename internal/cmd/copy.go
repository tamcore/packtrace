package cmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"

	"github.com/tamcore/packtrace/internal/store"
)

// exitConflict tells a script that the target has other data, which a repetition cannot solve.
const exitConflict = 3

func copyToPostgres(args []string, out, errw io.Writer) int {
	var yes bool
	dir, ok := parse("copy-to-postgres", args, errw, func(fs *flag.FlagSet) {
		fs.BoolVar(&yes, "yes", false, "keep the copy instead of a dry run")
	})
	url, err := databaseURL()
	if err != nil {
		return fail(errw, "copy failed", err)
	}
	if !ok || url == "" {
		return usageError(errw, "copy-to-postgres [--data DIR] [--yes], with the target in "+envURL+" or "+envFile)
	}
	// An interrupt rolls the target back and removes the temporary copy.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c, err := store.CopyToPostgres(ctx, dir, url, yes)
	if errors.Is(err, store.ErrConflict) {
		_, _ = fmt.Fprintf(errw, "copy refused: %v. Nothing changed. Use an empty database or schema.\n", err)
		return exitConflict
	}
	if err != nil {
		return fail(errw, "copy failed", err)
	}
	return printCopy(c, yes, out)
}

func printCopy(c store.Copy, yes bool, out io.Writer) int {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "Table\tSource\tCopied\tPresent\tPayload bytes\tSHA-256")
	copied := 0
	for _, t := range c.Tables {
		copied += t.Copied
		_, _ = fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%s\n", t.Name, t.Source, t.Copied, t.Present, t.Bytes, t.Digest)
	}
	if err := tw.Flush(); err != nil {
		return 1
	}
	text := "Copied and verified: %s. Sessions and setup codes stay behind.\n"
	switch {
	case copied == 0:
		text = "The target already has the same data: %s. Nothing changed.\n"
	case !yes:
		text = "Dry run: the copy works and was rolled back (%s). Stop the server, then repeat with --yes.\n"
	}
	_, _ = fmt.Fprintf(out, text, summary(c.Summary))
	return 0
}
