// Package winbaseline checks Windows Server against Microsoft's Azure security
// baseline and maps the outcome onto PatchMon compliance results.
package winbaseline

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Kinds of setting a rule can read.
const (
	KindRegistry    = "registry"
	KindAudit       = "audit"
	KindRight       = "right"
	KindAccount     = "account"
	KindUnsupported = "unsupported"
)

// TypeNumber is a number that Windows accepts as text or as a DWORD.
const TypeNumber = "REG_SZ or REG_DWORD"

// Account settings a rule can read.
const (
	AccountMinPasswordAge    = "MinimumPasswordAge"
	AccountMaxPasswordAge    = "MaximumPasswordAge"
	AccountMinPasswordLength = "MinimumPasswordLength"
	AccountPasswordHistory   = "PasswordHistoryLength"
	AccountComplexity        = "EnforcePasswordComplexity"
	AccountReversible        = "EnablePasswordReversibleEncryption"
	AccountLockoutThreshold  = "LockoutThreshold"
	AccountLockoutDuration   = "LockoutDuration"
	AccountLockoutReset      = "LockoutReset"
	AccountForceLogoff       = "ForceLogoffWhenHourExpire"
	AccountAnonymousNames    = "EnableAnonymousNameTranslation"
	AccountGuestEnabled      = "EnableGuestAccount"
	AccountAdminName         = "AdministratorAccountName"
	AccountGuestName         = "GuestAccountName"
)

var accountKeys = map[string]bool{
	AccountMinPasswordAge: true, AccountMaxPasswordAge: true, AccountMinPasswordLength: true, AccountPasswordHistory: true,
	AccountComplexity: true, AccountReversible: true, AccountLockoutThreshold: true, AccountLockoutDuration: true,
	AccountLockoutReset: true, AccountForceLogoff: true, AccountAnonymousNames: true, AccountGuestEnabled: true,
	AccountAdminName: true, AccountGuestName: true,
}

var (
	auditKeyRe    = regexp.MustCompile(`^\{[0-9A-F]{8}(-[0-9A-F]{4}){3}-[0-9A-F]{12}\}$`)
	rightKeyRe    = regexp.MustCompile(`^Se[A-Za-z]+(Privilege|Right)$`)
	registryTypes = map[string]bool{"REG_DWORD": true, "REG_SZ": true, "REG_MULTI_SZ": true, "REG_BINARY": true, TypeNumber: true}
)

// Validate reports a check the readers do not understand.
func (c Check) Validate() error {
	ok := false
	switch c.Kind {
	case KindRegistry:
		ok = c.Key != "" && c.Value != "" && registryTypes[c.Type] &&
			!strings.Contains(c.Key, `\\`) && !strings.Contains(strings.TrimPrefix(c.Value, `\\`), `\\`)
	case KindAudit:
		ok = auditKeyRe.MatchString(c.Key)
	case KindRight:
		ok = rightKeyRe.MatchString(c.Key)
	case KindAccount:
		ok = accountKeys[c.Key]
	case KindUnsupported:
		ok = true
	}
	if !ok {
		return fmt.Errorf("unusable check %+v", c)
	}
	return nil
}

// Server roles a rule can apply to.
const (
	RoleDomainController = "dc"
	RoleMember           = "member"
	RoleWorkgroup        = "workgroup"
)

// Bundle is the converted baseline for one Windows Server version.
type Bundle struct {
	Source string `json:"source"`
	OS     int    `json:"os"`
	Rules  []Rule `json:"rules"`
}

// Rule is one setting with the value expected for each server role.
type Rule struct {
	ID       string          `json:"id"`
	Title    string          `json:"title"`
	Section  string          `json:"section"`
	Severity string          `json:"severity"`
	Check    Check           `json:"check"`
	Expect   map[string]Expr `json:"expect"`
}

// Check says where the setting is read.
type Check struct {
	Kind  string `json:"kind"`
	Key   string `json:"key,omitempty"`
	Value string `json:"value,omitempty"`
	Type  string `json:"type,omitempty"`
}

// ForRole returns the rules that apply to a server role.
func (b *Bundle) ForRole(role string) []Rule {
	out := make([]Rule, 0, len(b.Rules))
	for _, r := range b.Rules {
		if _, ok := r.Expect[role]; ok {
			out = append(out, r)
		}
	}
	return out
}

// DecodeBundle reads a JSON bundle.
func DecodeBundle(r io.Reader) (*Bundle, error) {
	var b Bundle
	if err := json.NewDecoder(r).Decode(&b); err != nil {
		return nil, fmt.Errorf("decode Windows baseline: %w", err)
	}
	return &b, nil
}

// EncodeBundle writes a bundle with one rule per line, so content changes show up as line diffs.
func EncodeBundle(w io.Writer, b *Bundle) error {
	var buf bytes.Buffer
	line := func(v any) error {
		var lb bytes.Buffer
		enc := json.NewEncoder(&lb)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			return err
		}
		buf.Write(bytes.TrimRight(lb.Bytes(), "\n"))
		return nil
	}
	buf.WriteString("{\n\"source\": ")
	if err := line(b.Source); err != nil {
		return err
	}
	fmt.Fprintf(&buf, ",\n\"os\": %d,\n\"rules\": [\n", b.OS)
	for i, r := range b.Rules {
		if err := line(r); err != nil {
			return err
		}
		if i < len(b.Rules)-1 {
			buf.WriteByte(',')
		}
		buf.WriteByte('\n')
	}
	buf.WriteString("]\n}\n")
	_, err := w.Write(buf.Bytes())
	return err
}
