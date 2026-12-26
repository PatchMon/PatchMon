package migrate

import (
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"

	"github.com/golang-migrate/migrate/v4/database"
	"github.com/jackc/pgx/v5/pgconn"
)

// StepError is a migration that failed, with its number.
type StepError struct {
	Source  string
	Version uint
	Err     error
}

func (e *StepError) Error() string { return e.Err.Error() }
func (e *StepError) Unwrap() error { return e.Err }

const uniqueAccountsMigration = 87

var accountClash = regexp.MustCompile(`\(\d+ rows: |\(username '`)

var addresses = regexp.MustCompile(`\b(host|role|user) "[^"]*"`)

// Reason describes err for output that people copy: without values from the customer's tables, the address of the
// database server or the name of the database user. The error itself can hold them.
func Reason(err error) string {
	what := "the database refused"
	var step *StepError
	if errors.As(err, &step) {
		what = fmt.Sprintf("%s migration %d failed", step.Source, step.Version)
	}
	cause := err
	var dbErr database.Error
	if errors.As(err, &dbErr) && dbErr.OrigErr != nil {
		cause = dbErr.OrigErr // database.Error does not unwrap
	}
	code, message := serverError(cause)
	switch {
	case code == "" && step != nil:
		return what + ": " + connectionReason(cause)
	case code == "":
		return connectionReason(err)
	case step != nil && step.Source == coreSource.label && step.Version == uniqueAccountsMigration && code == "P0001":
		return fmt.Sprintf(`%s: accounts with the same name or email (%d clashes). See "Fix: Duplicate Usernames or Emails Block Startup" in the operator guide`,
			what, len(accountClash.FindAllString(err.Error(), -1)))
	case strings.Contains(" 08 0A 25 28 3D 40 42 53 54 55 57 58 XX ", " "+code[:2]+" "):
		return fmt.Sprintf("%s: %s (%s)", what, addresses.ReplaceAllString(message, "$1 (name left out)"), code)
	}
	return fmt.Sprintf("%s on the data in this database (%s)", what, code)
}

// serverError returns the SQLSTATE and message of an error that Postgres sent, from either of our two drivers.
func serverError(err error) (code, message string) {
	var pqErr interface {
		SQLState() string
		Get(byte) string
	}
	if errors.As(err, &pqErr) && len(pqErr.SQLState()) == 5 {
		return pqErr.SQLState(), pqErr.Get('M')
	}
	var pgxErr *pgconn.PgError
	if errors.As(err, &pgxErr) && len(pgxErr.Code) == 5 {
		return pgxErr.Code, pgxErr.Message
	}
	return "", ""
}

func connectionReason(err error) string {
	var dns *net.DNSError
	var op *net.OpError
	var parse *pgconn.ParseConfigError
	var wrongName x509.HostnameError
	switch {
	case errors.As(err, &dns):
		return "the database server was not found by its name"
	case errors.As(err, &op) && op.Err != nil:
		return "the database server cannot be reached: " + op.Err.Error()
	case errors.As(err, &parse):
		return "the database URL is not valid"
	case errors.As(err, &wrongName):
		return "the certificate of the database server is for another name"
	}
	return err.Error()
}
