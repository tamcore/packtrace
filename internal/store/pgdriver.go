package store

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"regexp"
	"strconv"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

var placeholder = regexp.MustCompile(`\?(\d*)`)

// rebind turns the SQLite placeholders ? and ?2 into $1 and $2. A statement must not contain another question mark.
func rebind(query string) string {
	n := 0
	return placeholder.ReplaceAllStringFunc(query, func(p string) string {
		if p != "?" {
			return "$" + p[1:]
		}
		n++
		return "$" + strconv.Itoa(n)
	})
}

// hints explain the server errors that a wrong configuration causes.
var hints = map[string]string{
	"28P01": "the server refused the login",
	"28000": "the server refused the login",
	"3D000": "the database does not exist",
	"3F000": "the schema does not exist",
	"42501": "the role lacks a permission",
	"55P03": "another write holds the lock",
	"53300": "the server has no free connection",
}

// redact replaces every error of the driver, because its text can hold the user, the DSN or stored values.
func redact(err error) error {
	switch {
	case err == nil, err == io.EOF:
		return err
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded), pgconn.Timeout(err):
		return context.DeadlineExceeded
	case errors.Is(err, driver.ErrBadConn), pgconn.SafeToRetry(err):
		return driver.ErrBadConn
	}
	return explain(err)
}

func explain(err error) serverError {
	if e, ok := errors.AsType[*pgconn.PgError](err); ok {
		state := "SQLSTATE " + e.Code
		text := state
		if hint := hints[e.Code]; hint != "" {
			text = hint + ", " + text
		}
		if e.ConstraintName != "" {
			text += ", constraint " + e.ConstraintName
		}
		return serverError{text, state}
	}
	if untrusted(err) {
		return serverError{text: "the server certificate is not trusted or belongs to another host"}
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return serverError{text: "the host name does not resolve"}
	}
	return serverError{text: "no usable connection, check the host, the port and sslmode"}
}

func untrusted(err error) bool {
	_, verify := errors.AsType[*tls.CertificateVerificationError](err)
	_, authority := errors.AsType[x509.UnknownAuthorityError](err)
	_, host := errors.AsType[x509.HostnameError](err)
	return verify || authority || host
}

// connector and the types below adapt pgx to the statements of this package and hide the text of its errors.
type connector struct{ driver.Connector }

func (c connector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		text := explain(err)
		if err = redact(err); err == driver.ErrBadConn {
			err = text // a retry of the pool would lose the reason
		}
		return nil, err
	}
	return pgConn{conn.(*stdlib.Conn)}, nil
}

type pgConn struct{ *stdlib.Conn }

func (c pgConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	res, err := c.Conn.ExecContext(ctx, rebind(query), args)
	return res, redact(err)
}

func (c pgConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.Conn.QueryContext(ctx, rebind(query), args)
	if err != nil {
		return nil, redact(err)
	}
	return pgRows{rows}, nil
}

func (c pgConn) Prepare(string) (driver.Stmt, error) { return nil, errPrepare }

func (c pgConn) PrepareContext(context.Context, string) (driver.Stmt, error) { return nil, errPrepare }

var errPrepare = errors.New("explicit prepared statements are not supported")

type pgRows struct{ driver.Rows }

func (r pgRows) Next(dest []driver.Value) error { return redact(r.Rows.Next(dest)) }

// BeginTx fixes the isolation level. With a stricter default of the server, a transaction that waited for the vehicle
// lock would still read the state from before the wait.
func (c pgConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	opts.Isolation = driver.IsolationLevel(sql.LevelReadCommitted)
	tx, err := c.Conn.BeginTx(ctx, opts)
	if err != nil {
		return nil, redact(err)
	}
	return pgTx{tx}, nil
}

type pgTx struct{ driver.Tx }

func (t pgTx) Commit() error { return redact(t.Tx.Commit()) }

func (t pgTx) Rollback() error { return redact(t.Tx.Rollback()) }
