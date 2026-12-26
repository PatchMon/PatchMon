package winbaseline

import (
	"encoding/binary"
	"encoding/csv"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Windows gives these rights to accounts on every installation, so an export without them is not complete.
var alwaysHeld = []string{"SeChangeNotifyPrivilege", "SeBackupPrivilege"}

type securityPolicy struct {
	access map[string]string
	rights map[string][]string
}

func decodeUTF16(b []byte) string {
	if len(b) < 2 || b[0] != 0xFF || b[1] != 0xFE {
		return string(b)
	}
	b = b[2:]
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

func parseSecurityPolicy(data []byte) (*securityPolicy, error) {
	p := &securityPolicy{access: map[string]string{}, rights: map[string][]string{}}
	section := ""
	seen := map[string]bool{}
	for _, line := range strings.Split(decodeUTF16(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(line)
			seen[section] = true
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		switch section {
		case "[system access]":
			p.access[name] = strings.TrimSpace(strings.Trim(value, `"`))
		case "[privilege rights]":
			p.rights[name] = splitList(value)
		}
	}
	if !seen["[system access]"] || !seen["[privilege rights]"] {
		return nil, errors.New("the exported security policy is incomplete")
	}
	for _, name := range alwaysHeld {
		if len(p.rights[name]) == 0 {
			return nil, fmt.Errorf("the exported security policy is incomplete: nobody holds %s", name)
		}
	}
	return p, nil
}

func (p *securityPolicy) account(name string) Value {
	v, ok := p.access[name]
	if !ok {
		return Value{Missing: true}
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return IntValue(n)
	}
	return TextValue(v)
}

func parseAuditPolicy(data []byte) (map[string]int64, error) {
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(decodeUTF16(data), "\ufeff")))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	rows, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	system := ""
	for _, row := range rows {
		if len(row) < 7 || !auditKeyRe.MatchString(strings.ToUpper(strings.TrimSpace(row[3]))) {
			continue
		}
		if len(out) == 0 {
			system = row[1]
		}
		if row[1] != system {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(row[6]), 10, 64)
		if err != nil || n < 0 || n > 3 {
			return nil, errors.New("the exported audit policy has an unknown setting value")
		}
		out[strings.ToUpper(strings.TrimSpace(row[3]))] = n
	}
	if len(out) == 0 {
		return nil, errors.New("the exported audit policy is empty")
	}
	return out, nil
}
