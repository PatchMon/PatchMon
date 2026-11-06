package privileged

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Policy modes.
const (
	ModeFull         = "full"
	ModeSecurityOnly = "security-only"
	ModeReportOnly   = "report-only"
)

// Policy is the root-owned host policy in policy.yaml.
type Policy struct {
	Mode              string
	RunAsRoot         bool
	AllowCompliance   bool
	AllowRemediation  bool
	AllowDockerSocket bool
}

// DefaultPolicy applies when policy.yaml is missing.
func DefaultPolicy() Policy {
	return Policy{
		Mode:              ModeFull,
		AllowCompliance:   true,
		AllowRemediation:  true,
		AllowDockerSocket: true,
	}
}

// DefaultPolicyYAML is what harden writes when policy.yaml is missing.
func DefaultPolicyYAML(runAsRoot bool) []byte {
	return fmt.Appendf(nil, `mode: full
run_as_root: %t
allow_compliance: true
allow_remediation: true
allow_docker_socket: true
`, runAsRoot)
}

func reportOnlyPolicy() Policy {
	return Policy{Mode: ModeReportOnly}
}

// LoadPolicy reads path: missing gives the defaults, untrusted or unparseable gives report-only.
func LoadPolicy(path string) (Policy, []string) {
	if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return reportOnlyPolicy(), []string{fmt.Sprintf("%s is a symlink; treating as report-only", path)}
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return DefaultPolicy(), nil
	}
	if err != nil {
		return reportOnlyPolicy(), []string{fmt.Sprintf("cannot open %s (%v); treating as report-only", path, err)}
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return reportOnlyPolicy(), []string{fmt.Sprintf("cannot stat %s (%v); treating as report-only", path, err)}
	}
	if why := untrustedPolicyFile(info); why != "" {
		return reportOnlyPolicy(), []string{fmt.Sprintf("%s %s; treating as report-only", path, why)}
	}
	data, err := io.ReadAll(io.LimitReader(f, 64<<10+1))
	if err != nil {
		return reportOnlyPolicy(), []string{fmt.Sprintf("cannot read %s (%v); treating as report-only", path, err)}
	}
	if len(data) > 64<<10 {
		return reportOnlyPolicy(), []string{fmt.Sprintf("%s is larger than 64 KiB; treating as report-only", path)}
	}
	return ParsePolicy(data)
}

// ParsePolicy parses policy YAML. Unknown keys are reported and ignored.
func ParsePolicy(data []byte) (Policy, []string) {
	p := DefaultPolicy()
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return reportOnlyPolicy(), []string{fmt.Sprintf("policy does not parse (%v); treating as report-only", err)}
	}
	var warnings []string
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := raw[k]
		switch k {
		case "mode":
			s, ok := v.(string)
			s = strings.TrimSpace(s)
			if !ok || (s != ModeFull && s != ModeSecurityOnly && s != ModeReportOnly) {
				return reportOnlyPolicy(), append(warnings, fmt.Sprintf("policy mode %v is not full, security-only or report-only; treating as report-only", v))
			}
			p.Mode = s
		case "run_as_root", "allow_compliance", "allow_remediation", "allow_docker_socket":
			b, ok := v.(bool)
			if !ok {
				return reportOnlyPolicy(), append(warnings, fmt.Sprintf("policy %s must be true or false; treating as report-only", k))
			}
			switch k {
			case "run_as_root":
				p.RunAsRoot = b
			case "allow_compliance":
				p.AllowCompliance = b
			case "allow_remediation":
				p.AllowRemediation = b
			case "allow_docker_socket":
				p.AllowDockerSocket = b
			}
		default:
			warnings = append(warnings, fmt.Sprintf("policy key %q is not recognised and was ignored", k))
		}
	}
	return p, warnings
}

// Check returns why the policy refuses req, or nil.
func (p Policy) Check(req *Request) error {
	switch req.Op {
	case OpVersion, OpAgentUpdate, OpAgentRestart:
		return nil
	case OpPkgRefresh:
		if p.Mode == ModeReportOnly {
			return refused("package cache refresh", p)
		}
		return nil
	case OpPkgPatch:
		if req.DryRun {
			return nil
		}
		switch p.Mode {
		case ModeFull:
			return nil
		case ModeSecurityOnly:
			if SecurityOnlySupported(req.Manager) {
				return nil
			}
			return fmt.Errorf("host policy is security-only, and %s cannot limit an upgrade to security updates. Nothing was changed. Patch this host from the shell, or change mode in /etc/patchmon/policy.yaml", req.Manager)
		}
		return refused("patching", p)
	case OpComplianceInstall, OpSSGUpdate, OpDockerBench:
		if !p.AllowCompliance {
			return fmt.Errorf("host policy sets allow_compliance: false in /etc/patchmon/policy.yaml, so %s was refused", req.Op)
		}
		return nil
	case OpOscapScan:
		if !p.AllowCompliance {
			return fmt.Errorf("host policy sets allow_compliance: false in /etc/patchmon/policy.yaml, so the OpenSCAP scan was refused")
		}
		if req.Remediate && !p.AllowRemediation {
			return fmt.Errorf("host policy sets allow_remediation: false in /etc/patchmon/policy.yaml, so remediation was refused")
		}
		return nil
	case OpDockerGrant:
		if !p.AllowDockerSocket {
			return fmt.Errorf("host policy sets allow_docker_socket: false in /etc/patchmon/policy.yaml")
		}
		return nil
	}
	return fmt.Errorf("op %q is not permitted", req.Op)
}

// SecurityOnlySupported reports whether manager can restrict a patch run to security updates.
func SecurityOnlySupported(manager string) bool {
	return manager == "dnf" || manager == "yum"
}

func refused(what string, p Policy) error {
	return fmt.Errorf("host policy is %s in /etc/patchmon/policy.yaml, so %s was refused. Nothing was changed", p.Mode, what)
}
