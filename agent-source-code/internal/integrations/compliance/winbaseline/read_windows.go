//go:build windows

package winbaseline

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"patchmon-agent/internal/procgroup"
	"patchmon-agent/internal/winsec"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	exportTimeout   = 60 * time.Second
	exportRoot      = "baseline-tmp"
	exportDirPrefix = "pm-"
	maxPolicyFile   = 4 << 20
)

var exports = procgroup.NewTracker()

// Stop ends a running scan and refuses new ones. The service calls it when it is stopped.
func Stop() { exports.Stop(500 * time.Millisecond) }

// CleanUp removes export folders an earlier agent process left behind.
func CleanUp() {
	if root, err := winsec.SecureAgentDir(exportRoot); err == nil {
		removeExports(root, 0)
	}
}

var accountNames = map[string]string{
	AccountMinPasswordAge:    "MinimumPasswordAge",
	AccountMaxPasswordAge:    "MaximumPasswordAge",
	AccountMinPasswordLength: "MinimumPasswordLength",
	AccountPasswordHistory:   "PasswordHistorySize",
	AccountComplexity:        "PasswordComplexity",
	AccountReversible:        "ClearTextPassword",
	AccountLockoutThreshold:  "LockoutBadCount",
	AccountLockoutDuration:   "LockoutDuration",
	AccountLockoutReset:      "ResetLockoutCount",
	AccountForceLogoff:       "ForceLogoffWhenHourExpire",
	AccountAnonymousNames:    "LSAAnonymousNameLookup",
	AccountGuestEnabled:      "EnableGuestAccount",
	AccountAdminName:         "NewAdministratorName",
	AccountGuestName:         "NewGuestName",
}

type hostReader struct {
	policy   *securityPolicy
	policyE  error
	audit    map[string]int64
	auditE   error
	exported bool
}

// Read implements Reader.
func (r *hostReader) Read(ctx context.Context, c Check) (Value, error) {
	if c.Kind == KindRegistry {
		return readRegistry(c)
	}
	if !r.exported {
		r.policy, r.policyE = exportSecurityPolicy(ctx)
		r.audit, r.auditE = exportAuditPolicy(ctx)
		r.exported = true
	}
	switch c.Kind {
	case KindAudit:
		if r.auditE != nil {
			return Value{}, r.auditE
		}
		n, ok := r.audit[c.Key]
		if !ok {
			return Value{}, errors.New("this Windows version does not report the subcategory")
		}
		return IntValue(n), nil
	case KindRight, KindAccount:
		if r.policyE != nil {
			return Value{}, r.policyE
		}
		if c.Kind == KindRight {
			return ListValue(toSIDs(r.policy.rights[c.Key])...), nil
		}
		name, ok := accountNames[c.Key]
		if !ok {
			return Value{}, fmt.Errorf("unknown account setting %q", c.Key)
		}
		v, err := r.policy.account(name)
		if err != nil {
			return Value{}, err
		}
		if c.Key == AccountAdminName || c.Key == AccountGuestName {
			if v.Text == "" {
				return Value{}, errors.New("the export does not name the account")
			}
			if c.Key == AccountGuestName && !englishWindows() {
				return v, errNotJudged
			}
		}
		return v, nil
	}
	return Value{}, fmt.Errorf("unknown kind of setting %q", c.Kind)
}

func englishWindows() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Nls\Language`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer func() { _ = k.Close() }()
	s, _, err := k.GetStringValue("InstallLanguage")
	if err != nil {
		return false
	}
	id, err := strconv.ParseUint(s, 16, 16)
	return err == nil && id&0x3FF == windows.LANG_ENGLISH
}

func toSIDs(accounts []string) []string {
	out := make([]string, 0, len(accounts))
	for _, a := range accounts {
		if sid, ok := strings.CutPrefix(a, "*"); ok {
			out = append(out, sid)
			continue
		}
		if sid, _, _, err := windows.LookupSID("", a); err == nil {
			a = sid.String()
		}
		out = append(out, a)
	}
	return out
}

var registryTypeNames = map[uint32]string{
	registry.NONE: "REG_NONE", registry.SZ: "REG_SZ", registry.EXPAND_SZ: "REG_EXPAND_SZ", registry.BINARY: "REG_BINARY",
	registry.DWORD: "REG_DWORD", registry.MULTI_SZ: "REG_MULTI_SZ", registry.QWORD: "REG_QWORD",
}

func readRegistry(c Check) (Value, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, c.Key, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return Value{Missing: true}, nil
	}
	if err != nil {
		return Value{}, err
	}
	defer func() { _ = k.Close() }()
	_, typ, err := k.GetValue(c.Value, nil)
	if errors.Is(err, registry.ErrNotExist) {
		return Value{Missing: true}, nil
	}
	if err != nil {
		return Value{}, err
	}
	switch {
	case c.Type == TypeNumber && typ == registry.SZ:
		s, _, err := k.GetStringValue(c.Value)
		if err != nil {
			return Value{}, err
		}
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		if err != nil {
			return TextValue(s), nil
		}
		return IntValue(n), nil
	case (c.Type == "REG_DWORD" || c.Type == TypeNumber) && (typ == registry.DWORD || typ == registry.QWORD):
		n, _, err := k.GetIntegerValue(c.Value)
		return IntValue(int64(n)), err
	case c.Type == "REG_SZ" && (typ == registry.SZ || typ == registry.EXPAND_SZ):
		s, _, err := k.GetStringValue(c.Value)
		return TextValue(s), err
	case c.Type == "REG_MULTI_SZ" && typ == registry.MULTI_SZ:
		list, _, err := k.GetStringsValue(c.Value)
		return ListValue(slices.DeleteFunc(list, func(s string) bool { return s == "" })...), err
	case c.Type == "REG_BINARY" && typ == registry.BINARY:
		b, _, err := k.GetBinaryValue(c.Value)
		return TextValue(hex.EncodeToString(b)), err
	}
	name := registryTypeNames[typ]
	if name == "" {
		name = fmt.Sprintf("registry type %d", typ)
	}
	return Value{WrongType: name}, nil
}

func exportSecurityPolicy(ctx context.Context) (*securityPolicy, error) {
	data, err := export(ctx, "secedit.exe", "policy.inf", func(file string) []string {
		return []string{"/export", "/areas", "SECURITYPOLICY", "USER_RIGHTS", "/cfg", file, "/log", file + ".log", "/quiet"}
	})
	if err != nil {
		return nil, err
	}
	return parseSecurityPolicy(data)
}

func exportAuditPolicy(ctx context.Context) (map[string]int64, error) {
	data, err := export(ctx, "auditpol.exe", "audit.csv", func(file string) []string {
		return []string{"/backup", "/file:" + file}
	})
	if err != nil {
		return nil, err
	}
	return parseAuditPolicy(data)
}

func removeExports(root string, age time.Duration) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), exportDirPrefix) {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) >= age {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

func export(ctx context.Context, tool, name string, args func(file string) []string) ([]byte, error) {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	root, err := winsec.SecureAgentDir(exportRoot)
	if err != nil {
		return nil, err
	}
	removeExports(root, 2*exportTimeout)
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	dir := filepath.Join(root, exportDirPrefix+hex.EncodeToString(id[:]))
	if err := winsec.CreatePrivateDir(dir); err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	ctx, release := exports.Track(ctx)
	defer release()
	ctx, cancel := context.WithTimeout(ctx, exportTimeout)
	defer cancel()
	file := filepath.Join(dir, name)
	cmd := exec.CommandContext(ctx, filepath.Join(sys, tool), args(file)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TEMP="+dir, "TMP="+dir)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, fmt.Errorf("%s: %w", tool, err)
	}
	fi, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if fi.Size() > maxPolicyFile {
		return nil, fmt.Errorf("%s wrote %d bytes, more than expected", tool, fi.Size())
	}
	return os.ReadFile(file)
}
