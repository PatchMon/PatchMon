package licfmt

import "errors"

// Code is a stable verification error code shared with PatchMon's verifier.
type Code string

// Verification error codes, as listed in design doc section 6.8.
const (
	CodeMalformed          Code = "malformed"
	CodeUnknownKid         Code = "unknown_kid"
	CodeBadSignature       Code = "bad_signature"
	CodeNonCanonical       Code = "non_canonical"
	CodeUnknownField       Code = "unknown_field"
	CodeClassViolation     Code = "class_violation"
	CodeWrongInstall       Code = "wrong_install"
	CodeNotYetValid        Code = "not_yet_valid"
	CodeExpired            Code = "expired"
	CodeUnsupportedVersion Code = "unsupported_version"
)

// Error is returned by every function in this package that rejects input.
type Error struct {
	Code   Code
	Detail string
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return "licfmt: " + string(e.Code)
	}
	return "licfmt: " + string(e.Code) + ": " + e.Detail
}

// CodeOf returns the Code carried by err, or "" when err is not an *Error.
func CodeOf(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func fail(c Code, detail string) error {
	return &Error{Code: c, Detail: detail}
}
