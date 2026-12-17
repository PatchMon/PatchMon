package licfmt

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"
)

// TimeLayout is the only accepted timestamp form inside a payload.
const TimeLayout = "2006-01-02T15:04:05Z"

// Version is the base payload version; VersionLabelled adds the optional label and label_colour fields.
const (
	Version         = 1
	VersionLabelled = 2
)

// Limits from design doc section 6.3.
const (
	MaxCustomerBytes = 200
	MaxLabelBytes    = 40
	MaxCap           = 1000000
	MaxGraceDays     = 30
	maxInt           = 1<<31 - 1
)

// Mode values.
const (
	ModeOnline  = "online"
	ModeOffline = "offline"
)

// Over-limit values.
const (
	OverLimitWarn  = "warn"
	OverLimitBlock = "block"
)

// Payload is the licence payload. Field order here is the canonical order.
type Payload struct {
	Customer    string
	CustomerID  string
	DocID       string
	Expires     time.Time
	GraceDays   int
	InstallID   string
	Issued      time.Time
	Label       string
	LabelColour string
	LicenceID   string
	Limits      map[string]int
	MaxHosts    *int
	MaxUsers    *int
	MinHosts    int
	Mode        string
	Modules     []string
	NotBefore   time.Time
	OverLimit   string
	Plan        string
	TermEnd     time.Time
	Trial       bool
	V           int
}

var (
	reULID      = `[0-9A-HJKMNP-TV-Z]{26}`
	reCustomer  = regexp.MustCompile(`^cus_` + reULID + `$`)
	reDoc       = regexp.MustCompile(`^ldoc_` + reULID + `$`)
	reLicence   = regexp.MustCompile(`^lic_` + reULID + `$`)
	reInstallID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	reKey       = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	reTime      = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`)
	reUint      = regexp.MustCompile(`^(0|[1-9][0-9]{0,9})$`)
)

// ValidModuleKey reports whether s is a syntactically valid module key.
func ValidModuleKey(s string) bool { return reKey.MatchString(s) }

// ValidPlanKey reports whether s is a syntactically valid plan key (including "custom").
func ValidPlanKey(s string) bool { return reKey.MatchString(s) }

// Versions returns the payload versions this package verifies.
func Versions() []int { return []int{Version, VersionLabelled} }

func supportedVersion(v int) bool { return v == Version || v == VersionLabelled }

// ValidLabel reports whether s is a display label: 1 to 40 bytes, no forbidden or format characters, no leading or trailing white space.
func ValidLabel(s string) bool {
	if len(s) < 1 || len(s) > MaxLabelBytes || !ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	first, _ := utf8.DecodeRuneInString(s)
	last, _ := utf8.DecodeLastRuneInString(s)
	return !unicode.IsSpace(first) && !unicode.IsSpace(last)
}

// ValidLabelColour reports whether s is a syntactically valid label colour token.
func ValidLabelColour(s string) bool { return reKey.MatchString(s) }

// ValidInstallID reports whether s is a lowercase canonical UUID.
func ValidInstallID(s string) bool { return reInstallID.MatchString(s) }

// ValidString reports whether s is valid UTF-8 free of C0, C1, U+2028 and U+2029 characters.
func ValidString(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r <= 0x1f || (r >= 0x7f && r <= 0x9f) || r == 0x2028 || r == 0x2029 {
			return false
		}
	}
	return true
}

// Encode returns the canonical bytes of p, sorting modules; it does not apply the field rules in [Validate].
func Encode(p *Payload) ([]byte, error) {
	var b bytes.Buffer
	b.Grow(512)
	b.WriteByte('{')
	first := true
	key := func(k string) {
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.WriteByte('"')
		b.WriteString(k)
		b.WriteString(`":`)
	}
	var err error
	str := func(k, v string) {
		key(k)
		if err == nil {
			err = writeString(&b, k, v)
		}
	}
	num := func(k string, v int) {
		key(k)
		if err == nil && (v < 0 || v > maxInt) {
			err = fail(CodeMalformed, k+": integer out of range")
		}
		b.WriteString(strconv.Itoa(v))
	}
	ts := func(k string, t time.Time) {
		key(k)
		s, e := formatTime(t)
		if err == nil && e != nil {
			err = fail(CodeMalformed, k+": "+e.Error())
		}
		b.WriteByte('"')
		b.WriteString(s)
		b.WriteByte('"')
	}
	nullable := func(k string, v *int) {
		if v == nil {
			key(k)
			b.WriteString("null")
			return
		}
		num(k, *v)
	}

	str("customer", p.Customer)
	str("customer_id", p.CustomerID)
	str("doc_id", p.DocID)
	ts("expires", p.Expires)
	num("grace_days", p.GraceDays)
	str("install_id", p.InstallID)
	ts("issued", p.Issued)
	if p.Label != "" {
		str("label", p.Label)
	}
	if p.LabelColour != "" {
		str("label_colour", p.LabelColour)
	}
	str("licence_id", p.LicenceID)
	key("limits")
	b.WriteByte('{')
	for i, k := range sortedKeys(p.Limits) {
		if i > 0 {
			b.WriteByte(',')
		}
		if err == nil && !reKey.MatchString(k) {
			err = fail(CodeMalformed, "limits: invalid key "+strconv.Quote(k))
		}
		v := p.Limits[k]
		if err == nil && (v < 0 || v > maxInt) {
			err = fail(CodeMalformed, "limits: integer out of range")
		}
		b.WriteByte('"')
		b.WriteString(k)
		b.WriteString(`":`)
		b.WriteString(strconv.Itoa(v))
	}
	b.WriteByte('}')
	nullable("max_hosts", p.MaxHosts)
	nullable("max_users", p.MaxUsers)
	num("min_hosts", p.MinHosts)
	str("mode", p.Mode)
	key("modules")
	b.WriteByte('[')
	for i, m := range canonicalModules(p.Modules) {
		if i > 0 {
			b.WriteByte(',')
		}
		if err == nil {
			err = writeString(&b, "modules", m)
		}
	}
	b.WriteByte(']')
	ts("not_before", p.NotBefore)
	str("over_limit", p.OverLimit)
	str("plan", p.Plan)
	ts("term_end", p.TermEnd)
	key("trial")
	if p.Trial {
		b.WriteString("true")
	} else {
		b.WriteString("false")
	}
	num("v", p.V)
	b.WriteByte('}')
	if err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func sortedKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func canonicalModules(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

func writeString(b *bytes.Buffer, field, s string) error {
	if !ValidString(s) {
		return fail(CodeMalformed, field+": string contains a forbidden character or invalid UTF-8")
	}
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('"')
	return nil
}

func formatTime(t time.Time) (string, error) {
	u := t.UTC()
	if u.Nanosecond() != 0 {
		return "", fail(CodeMalformed, "timestamp has sub-second precision")
	}
	if u.Year() < 0 || u.Year() > 9999 {
		return "", fail(CodeMalformed, "timestamp year out of range")
	}
	return u.Format(TimeLayout), nil
}

// FormatTime renders t in the payload timestamp form. t must be whole seconds.
func FormatTime(t time.Time) (string, error) { return formatTime(t) }

func parseTime(s string) (time.Time, bool) {
	if !reTime.MatchString(s) {
		return time.Time{}, false
	}
	t, err := time.Parse(TimeLayout, s)
	if err != nil || t.Format(TimeLayout) != s {
		return time.Time{}, false
	}
	return t, true
}

// ParsePayload applies design doc 6.5 steps 4 to 6: strict parse, canonical re-encode check and field rules.
func ParsePayload(b []byte) (*Payload, error) {
	v, err := probeVersion(b)
	if err != nil {
		return nil, err
	}
	p, err := strictDecode(b, v == VersionLabelled)
	if err != nil {
		return nil, err
	}
	enc, err := Encode(p)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(enc, b) {
		return nil, fail(CodeNonCanonical, "payload is not in canonical form")
	}
	if err := Validate(p); err != nil {
		return nil, err
	}
	return p, nil
}

func probeVersion(b []byte) (int, error) {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(b, &probe); err != nil {
		return 0, fail(CodeMalformed, "payload is not a JSON object")
	}
	raw, ok := probe["v"]
	if !ok {
		return 0, nil
	}
	s := string(raw)
	if !reUint.MatchString(s) {
		return 0, nil
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return 0, nil
	}
	if !supportedVersion(v) {
		return 0, fail(CodeUnsupportedVersion, "payload version "+s)
	}
	return v, nil
}

type decoder struct {
	d *json.Decoder
}

func (d decoder) next() (json.Token, error) {
	t, err := d.d.Token()
	if err != nil {
		return nil, fail(CodeMalformed, "invalid JSON")
	}
	return t, nil
}

func (d decoder) str(field string) (string, error) {
	t, err := d.next()
	if err != nil {
		return "", err
	}
	s, ok := t.(string)
	if !ok {
		return "", fail(CodeMalformed, field+": expected string")
	}
	return s, nil
}

func (d decoder) integer(field string, nullable bool) (*int, error) {
	t, err := d.next()
	if err != nil {
		return nil, err
	}
	if t == nil {
		if nullable {
			return nil, nil
		}
		return nil, fail(CodeMalformed, field+": null not allowed")
	}
	n, ok := t.(json.Number)
	if !ok || !reUint.MatchString(string(n)) {
		return nil, fail(CodeMalformed, field+": expected non-negative integer")
	}
	v, err := strconv.ParseInt(string(n), 10, 64)
	if err != nil || v > maxInt {
		return nil, fail(CodeMalformed, field+": integer out of range")
	}
	i := int(v)
	return &i, nil
}

func (d decoder) timestamp(field string) (time.Time, error) {
	s, err := d.str(field)
	if err != nil {
		return time.Time{}, err
	}
	t, ok := parseTime(s)
	if !ok {
		return time.Time{}, fail(CodeMalformed, field+": invalid timestamp")
	}
	return t, nil
}

func strictDecode(b []byte, labelled bool) (*Payload, error) {
	d := decoder{d: json.NewDecoder(bytes.NewReader(b))}
	d.d.UseNumber()
	t, err := d.next()
	if err != nil {
		return nil, err
	}
	if t != json.Delim('{') {
		return nil, fail(CodeMalformed, "payload is not a JSON object")
	}
	p := &Payload{}
	seen := make(map[string]bool, 20)
	for d.d.More() {
		kt, err := d.next()
		if err != nil {
			return nil, err
		}
		k, ok := kt.(string)
		if !ok {
			return nil, fail(CodeMalformed, "invalid object key")
		}
		if seen[k] {
			return nil, fail(CodeMalformed, "duplicate key "+strconv.Quote(k))
		}
		seen[k] = true
		if !labelled && (k == "label" || k == "label_colour") {
			return nil, fail(CodeUnknownField, "unknown field "+strconv.Quote(k))
		}
		var ip *int
		switch k {
		case "customer":
			p.Customer, err = d.str(k)
		case "customer_id":
			p.CustomerID, err = d.str(k)
		case "doc_id":
			p.DocID, err = d.str(k)
		case "expires":
			p.Expires, err = d.timestamp(k)
		case "grace_days":
			if ip, err = d.integer(k, false); err == nil {
				p.GraceDays = *ip
			}
		case "install_id":
			p.InstallID, err = d.str(k)
		case "issued":
			p.Issued, err = d.timestamp(k)
		case "label":
			p.Label, err = d.str(k)
		case "label_colour":
			p.LabelColour, err = d.str(k)
		case "licence_id":
			p.LicenceID, err = d.str(k)
		case "limits":
			p.Limits, err = d.limits()
		case "max_hosts":
			p.MaxHosts, err = d.integer(k, true)
		case "max_users":
			p.MaxUsers, err = d.integer(k, true)
		case "min_hosts":
			if ip, err = d.integer(k, false); err == nil {
				p.MinHosts = *ip
			}
		case "mode":
			p.Mode, err = d.str(k)
		case "modules":
			p.Modules, err = d.modules()
		case "not_before":
			p.NotBefore, err = d.timestamp(k)
		case "over_limit":
			p.OverLimit, err = d.str(k)
		case "plan":
			p.Plan, err = d.str(k)
		case "term_end":
			p.TermEnd, err = d.timestamp(k)
		case "trial":
			var vt json.Token
			if vt, err = d.next(); err == nil {
				bv, ok := vt.(bool)
				if !ok {
					err = fail(CodeMalformed, "trial: expected boolean")
				}
				p.Trial = bv
			}
		case "v":
			if ip, err = d.integer(k, false); err == nil {
				p.V = *ip
			}
		default:
			return nil, fail(CodeUnknownField, "unknown field "+strconv.Quote(k))
		}
		if err != nil {
			return nil, err
		}
	}
	if t, err = d.next(); err != nil || t != json.Delim('}') {
		return nil, fail(CodeMalformed, "unterminated object")
	}
	if _, err := d.d.Token(); err != io.EOF {
		return nil, fail(CodeMalformed, "trailing data after payload")
	}
	for _, f := range fieldNames {
		if !seen[f] {
			return nil, fail(CodeMalformed, "missing field "+strconv.Quote(f))
		}
	}
	return p, nil
}

func (d decoder) modules() ([]string, error) {
	t, err := d.next()
	if err != nil {
		return nil, err
	}
	if t != json.Delim('[') {
		return nil, fail(CodeMalformed, "modules: expected array")
	}
	out := []string{}
	for d.d.More() {
		s, err := d.str("modules")
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	if t, err = d.next(); err != nil || t != json.Delim(']') {
		return nil, fail(CodeMalformed, "modules: unterminated array")
	}
	return out, nil
}

func (d decoder) limits() (map[string]int, error) {
	t, err := d.next()
	if err != nil {
		return nil, err
	}
	if t != json.Delim('{') {
		return nil, fail(CodeMalformed, "limits: expected object")
	}
	out := map[string]int{}
	for d.d.More() {
		kt, err := d.next()
		if err != nil {
			return nil, err
		}
		k, ok := kt.(string)
		if !ok {
			return nil, fail(CodeMalformed, "limits: invalid key")
		}
		if _, dup := out[k]; dup {
			return nil, fail(CodeMalformed, "limits: duplicate key "+strconv.Quote(k))
		}
		v, err := d.integer("limits."+k, false)
		if err != nil {
			return nil, err
		}
		out[k] = *v
	}
	if t, err = d.next(); err != nil || t != json.Delim('}') {
		return nil, fail(CodeMalformed, "limits: unterminated object")
	}
	return out, nil
}

var fieldNames = []string{
	"customer", "customer_id", "doc_id", "expires", "grace_days", "install_id", "issued",
	"licence_id", "limits", "max_hosts", "max_users", "min_hosts", "mode", "modules", "not_before",
	"over_limit", "plan", "term_end", "trial", "v",
}

// Validate applies the field rules of design doc 6.3; grace_days above 30 is left to [CheckClass].
func Validate(p *Payload) error {
	bad := func(msg string) error { return fail(CodeMalformed, msg) }
	switch {
	case !supportedVersion(p.V):
		return fail(CodeUnsupportedVersion, "payload version "+strconv.Itoa(p.V))
	case p.V == Version && (p.Label != "" || p.LabelColour != ""):
		return bad("label: requires payload version 2")
	case p.V == VersionLabelled && !ValidLabel(p.Label):
		return bad("label: must be 1..40 bytes with no format characters or outer white space")
	case p.LabelColour != "" && !ValidLabelColour(p.LabelColour):
		return bad("label_colour: invalid format")
	case len(p.Customer) < 1 || len(p.Customer) > MaxCustomerBytes || !ValidString(p.Customer):
		return bad("customer: must be 1..200 bytes")
	case !reCustomer.MatchString(p.CustomerID):
		return bad("customer_id: invalid format")
	case !reDoc.MatchString(p.DocID):
		return bad("doc_id: invalid format")
	case !reLicence.MatchString(p.LicenceID):
		return bad("licence_id: invalid format")
	case !reInstallID.MatchString(p.InstallID):
		return bad("install_id: must be a lowercase canonical UUID")
	case !p.Expires.After(p.NotBefore):
		return bad("expires: must be after not_before")
	case p.NotBefore.Before(p.Issued.Add(-24 * time.Hour)):
		return bad("not_before: must not be more than 1 day before issued")
	case p.TermEnd.Before(p.Expires):
		return bad("term_end: must not be before expires")
	case p.GraceDays < 0:
		return bad("grace_days: must not be negative")
	case p.MaxHosts != nil && (*p.MaxHosts < 1 || *p.MaxHosts > MaxCap):
		return bad("max_hosts: must be 1..1000000 or null")
	case p.MaxUsers != nil && (*p.MaxUsers < 1 || *p.MaxUsers > MaxCap):
		return bad("max_users: must be 1..1000000 or null")
	case p.MinHosts < 0 || p.MinHosts > MaxCap:
		return bad("min_hosts: must be 0..1000000")
	case p.Mode != ModeOnline && p.Mode != ModeOffline:
		return bad("mode: must be online or offline")
	case p.OverLimit != OverLimitWarn && p.OverLimit != OverLimitBlock:
		return bad("over_limit: must be warn or block")
	case !reKey.MatchString(p.Plan):
		return bad("plan: invalid format")
	}
	for k, v := range p.Limits {
		if !reKey.MatchString(k) {
			return bad("limits: invalid key " + strconv.Quote(k))
		}
		if v < 0 || v > MaxCap {
			return bad("limits: " + k + " must be 0..1000000")
		}
	}
	for _, m := range p.Modules {
		if !reKey.MatchString(m) {
			return bad("modules: invalid key " + strconv.Quote(m))
		}
	}
	return nil
}

// CheckClass applies the key-class rules (step 7 of 6.5).
func CheckClass(p *Payload, c Class) error {
	limit, ok := c.MaxValidity()
	if !ok {
		return fail(CodeClassViolation, "unknown key class "+strconv.Quote(string(c)))
	}
	if p.Expires.Sub(p.NotBefore) > limit {
		return fail(CodeClassViolation, "validity exceeds the "+string(c)+" class limit")
	}
	if c == ClassOnline && p.NotBefore.After(p.Issued.Add(OnlineMaxLead)) {
		return fail(CodeClassViolation, "online-class documents may not start more than 1 day after issued")
	}
	if p.GraceDays > MaxGraceDays {
		return fail(CodeClassViolation, "grace_days exceeds 30")
	}
	return nil
}
