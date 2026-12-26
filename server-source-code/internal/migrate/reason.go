package migrate

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/golang-migrate/migrate/v4/database"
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

// Reason describes err without values from the customer's tables, for output that people copy. The error itself holds them.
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
	var pgErr interface {
		SQLState() string
		Get(byte) string
	}
	switch {
	case errors.As(cause, &pgErr) && len(pgErr.SQLState()) == 5:
	case step != nil:
		return what + ": " + cause.Error()
	default:
		return err.Error()
	}
	code := pgErr.SQLState()
	switch {
	case step != nil && step.Source == coreSource.label && step.Version == uniqueAccountsMigration && code == "P0001":
		return fmt.Sprintf(`%s: accounts with the same name or email (%d clashes). See "Fix: Duplicate Usernames or Emails Block Startup" in the operator guide`,
			what, len(accountClash.FindAllString(err.Error(), -1)))
	case strings.Contains(" 08 0A 25 28 3D 40 42 53 54 55 57 58 XX ", " "+code[:2]+" "):
		return fmt.Sprintf("%s: %s (%s)", what, pgErr.Get('M'), code)
	}
	return fmt.Sprintf("%s on the data in this database (%s)", what, code)
}
