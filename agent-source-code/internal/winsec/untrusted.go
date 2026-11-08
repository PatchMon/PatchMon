package winsec

import "errors"

// UntrustedError reports that an existing object failed the agent's checks, as opposed to an error reading it.
type UntrustedError struct {
	Path   string
	Reason string
}

func (e *UntrustedError) Error() string { return e.Path + ": " + e.Reason }

// IsUntrusted reports whether err is a definite verdict that an object is not the agent's, rather than a failure to check it.
func IsUntrusted(err error) bool {
	var u *UntrustedError
	return errors.As(err, &u)
}
