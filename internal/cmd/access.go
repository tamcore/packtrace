package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/tamcore/packtrace/internal/server"
	"github.com/tamcore/packtrace/internal/store"
)

// There are no flags for the first admin, because every local user can read the process list.
const (
	envAdminUser = "PACKTRACE_ADMIN_USER"
	envAdminPass = "PACKTRACE_ADMIN_PASS"
)

// prepareAccess creates the first admin before the server accepts requests, and warns about the default password. The
// access by VIN uses no account. Its errors are safe to print.
func prepareAccess(ctx context.Context, access server.Access, db *store.Store, log *slog.Logger) error {
	if access == server.ByVIN {
		return nil
	}
	login, named := os.LookupEnv(envAdminUser)
	password, secret := os.LookupEnv(envAdminPass)
	if (named || secret) && login == "" {
		login = "-" // no valid login, so that empty variables never select the default
	}
	password = strings.TrimRight(password, "\r\n") // a file in a Secret often ends with a line break
	err := db.CreateFirstAdmin(ctx, login, password, time.Now())
	if errors.Is(err, store.ErrFirstAdmin) {
		return fmt.Errorf("check %s and %s: %w", envAdminUser, envAdminPass, store.ErrFirstAdmin)
	}
	if err != nil {
		return errors.New("cannot prepare the accounts: " + store.ErrorClass(err))
	}
	warning, err := db.DefaultPasswordWarning(ctx)
	if err != nil {
		return errors.New("cannot check the accounts: " + store.ErrorClass(err))
	}
	if warning != "" {
		log.Warn(warning)
	}
	return nil
}
