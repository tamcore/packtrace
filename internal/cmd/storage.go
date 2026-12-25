package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/tamcore/packtrace/internal/store"
)

// There is no flag for the connection string, because every local user can read the process list.
const (
	envURL  = "PACKTRACE_DATABASE_URL"
	envFile = "PACKTRACE_DATABASE_URL_FILE"
)

// databaseURL returns the PostgreSQL connection string, or "" for SQLite. An empty setting is an error, so that a
// broken secret does not start a new SQLite history.
func databaseURL() (string, error) {
	url, direct := os.LookupEnv(envURL)
	file, named := os.LookupEnv(envFile)
	switch {
	case direct && named:
		return "", errors.New("set only one of " + envURL + " and " + envFile)
	case named:
		data, err := os.ReadFile(file)
		if err != nil {
			return "", errors.New("cannot read the file that " + envFile + " names")
		}
		url = string(data)
	case !direct:
		return "", nil
	}
	if url = strings.TrimSpace(url); url == "" {
		return "", errors.New("the PostgreSQL connection string is empty")
	}
	return url, nil
}

// missing reports whether the storage is a SQLite database in dir that does not exist.
func missing(dir string) bool {
	url, err := databaseURL()
	return err == nil && url == "" && !store.Exists(dir)
}

// openExisting never creates a database, because a wrong directory would look like an empty history.
func openExisting(dir string) (*store.Store, error) {
	if missing(dir) {
		return nil, fmt.Errorf("there is no database in %s. Check --data. It needs the same directory as the server",
			absolute(dir))
	}
	return openStore(dir)
}

func absolute(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

// openStore opens PostgreSQL if the environment names it, else the SQLite database in dir. Its errors are safe to
// print.
func openStore(dir string) (*store.Store, error) {
	url, err := databaseURL()
	if err != nil {
		return nil, err
	}
	if url != "" {
		return store.OpenPostgres(context.Background(), url)
	}
	db, err := store.Open(dir)
	if errors.Is(err, store.ErrOldData) {
		return nil, store.ErrOldData
	}
	if store.IsBusy(err) {
		return nil, errors.New("the database is busy, because another process holds its lock. Try again")
	}
	if err != nil {
		return nil, errors.New("cannot open state directory")
	}
	return db, nil
}

// onSQLite reports whether the storage is SQLite. The commands for its files cannot work with PostgreSQL.
func onSQLite(name string, errw io.Writer) bool {
	url, err := databaseURL()
	switch {
	case err != nil:
		_, _ = fmt.Fprintln(errw, err)
	case url != "":
		_, _ = fmt.Fprintf(errw, "%s works with SQLite only. Use pg_dump and pg_restore for PostgreSQL. "+
			"A dump contains the original inputs. Encrypt it.\n", name)
	default:
		return true
	}
	return false
}
