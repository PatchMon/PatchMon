package winbaseline

import (
	"fmt"
	"strings"
)

var auditNames = map[string]string{"0": "No auditing", "1": "Success", "2": "Failure", "3": "Success and failure"}

var sidNames = map[string]string{
	"S-1-1-0":      "Everyone",
	"S-1-5-4":      "Interactive",
	"S-1-5-6":      "Service",
	"S-1-5-9":      "Enterprise Domain Controllers",
	"S-1-5-11":     "Authenticated Users",
	"S-1-5-19":     "Local Service",
	"S-1-5-20":     "Network Service",
	"S-1-5-32-544": "Administrators",
	"S-1-5-32-545": "Users",
	"S-1-5-32-546": "Guests",
	"S-1-5-32-549": "Server Operators",
	"S-1-5-32-550": "Print Operators",
	"S-1-5-32-551": "Backup Operators",
	"S-1-5-32-555": "Remote Desktop Users",
	"S-1-5-113":    "Local account",
	"S-1-5-114":    "Local account and member of Administrators group",
	"S-1-5-83-0":   "Virtual Machines",
	"S-1-5-90-0":   "Window Manager Group",
	"S-1-5-80-3139157870-2983391045-3678747466-658725712-1809340420": "NT SERVICE\\WdiServiceHost",
	"S-1-5-82-3006700770-424185619-1745488364-794895919-4004696415":  "IIS APPPOOL\\DefaultAppPool",
}

// The new name of a built-in account is not reported: everyone who may read reports would see it.
func (c Check) isAccountName() bool {
	return c.Kind == KindAccount && (c.Key == AccountAdminName || c.Key == AccountGuestName)
}

// Where says in words where the setting is stored.
func (c Check) Where() string {
	switch c.Kind {
	case KindRegistry:
		return fmt.Sprintf(`Registry: HKEY_LOCAL_MACHINE\%s, value %s (%s)`, c.Key, c.Value, c.Type)
	case KindAudit:
		return "Advanced audit policy, subcategory " + c.Key
	case KindRight:
		return "User rights assignment, " + c.Key
	case KindAccount:
		return "Account policy, " + c.Key
	}
	return "Policy setting " + c.Key
}

func (c Check) name(v string) string {
	switch {
	case c.Kind == KindAudit && auditNames[v] != "":
		return auditNames[v]
	case c.Kind == KindRight && sidNames[strings.ToUpper(v)] != "":
		return sidNames[strings.ToUpper(v)]
	case v == "":
		return "empty"
	}
	return v
}

func (c Check) names(list []string) string {
	if len(list) == 0 {
		if c.Kind == KindRight {
			return "nobody"
		}
		return "empty"
	}
	out := make([]string, len(list))
	for i, v := range list {
		out[i] = c.name(v)
	}
	return strings.Join(out, ", ")
}

// Describe renders the value for the report.
func (v Value) Describe(c Check) string {
	switch {
	case v.Missing:
		return "Not set"
	case v.IsList:
		return c.names(v.List)
	}
	return c.name(v.scalar())
}

// Describe renders the comparison for the report.
func (e Expr) Describe(c Check) string {
	switch e.Op {
	case OpMissing:
		return "not set"
	case OpEqual, OpSame:
		return c.names(e.Values)
	case OpContains:
		return "contains " + c.names(e.Values)
	case OpAtLeast:
		return "includes " + c.names(e.Values)
	case OpAtMost:
		return "only " + c.names(e.Values)
	case OpRange:
		switch {
		case e.Min != nil && e.Max != nil:
			return fmt.Sprintf("%d to %d", *e.Min, *e.Max)
		case e.Min != nil:
			return fmt.Sprintf("%d or more", *e.Min)
		case e.Max != nil:
			return fmt.Sprintf("%d or less", *e.Max)
		}
	case OpNot:
		if len(e.Args) == 1 {
			return "not (" + e.Args[0].Describe(c) + ")"
		}
	case OpAny, OpAll:
		parts := make([]string, len(e.Args))
		for i, a := range e.Args {
			parts[i] = a.Describe(c)
		}
		return strings.Join(parts, map[string]string{OpAny: " or ", OpAll: " and "}[e.Op])
	}
	return e.Op
}
