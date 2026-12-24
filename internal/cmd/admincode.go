package cmd

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/tamcore/packtrace/internal/store"
)

// adminCode is the recovery for an admin without a password. It cannot create an account or give a role.
func adminCode(args []string, out, errw io.Writer) int {
	var login string
	dir, ok := parse("admin-code", args, errw, func(fs *flag.FlagSet) {
		fs.StringVar(&login, "login", "", "username of an admin; without it, the command lists the admins")
	})
	if !ok {
		return usageError(errw, "admin-code [--login NAME] [--data DIR]")
	}
	return withStore(dir, errw, func(ctx context.Context, db *store.Store) int {
		if login == "" {
			return listAdmins(ctx, db, out, errw)
		}
		return issueAdminCode(ctx, db, login, out, errw)
	})
}

func listAdmins(ctx context.Context, db *store.Store, out, errw io.Writer) int {
	list, err := db.Accounts(ctx, time.Now())
	if err != nil {
		return fail(errw, "cannot list the admins", err)
	}
	found := 0
	for _, e := range list {
		if e.Role != store.RoleAdmin {
			continue
		}
		found++
		if _, err = fmt.Fprintln(out, e.Login); err != nil {
			return 1
		}
	}
	if found == 0 {
		_, _ = fmt.Fprintln(errw, "there is no admin. The server creates one at its start with accounts")
		return 1
	}
	return 0
}

func issueAdminCode(ctx context.Context, db *store.Store, input string, out, errw io.Writer) int {
	login, _ := store.LoginFor(input) // "" if no account can have it
	now := time.Now()
	code, err := db.IssueAdminCode(ctx, login, now)
	if errors.Is(err, sql.ErrNoRows) {
		_, _ = fmt.Fprintln(errw, "no admin has this username. Without --login, the command lists the admins")
		return 1
	}
	if err != nil {
		return fail(errw, "cannot store the code", err)
	}
	const text = "One-time code for %s: %s\nValid once until %s, on the page /code. Older codes no longer work.\n"
	_, err = fmt.Fprintf(out, text, login, code, now.Add(store.SetupTTL).UTC().Format(time.RFC3339))
	if err != nil {
		return 1
	}
	return 0
}
