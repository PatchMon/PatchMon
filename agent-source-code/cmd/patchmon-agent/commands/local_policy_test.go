package commands

import (
	"errors"
	"io/fs"
	"testing"

	"patchmon-agent/internal/privileged"
)

func withHostPolicy(t *testing.T, p privileged.Policy) {
	t.Helper()
	saved := loadHostPolicy
	loadHostPolicy = func() (privileged.Policy, []string) { return p, nil }
	t.Cleanup(func() { loadHostPolicy = saved })
}

func TestLocalPolicyCheck(t *testing.T) {
	refused, _ := privileged.ParsePolicy([]byte("allow_compliance: false\n"))
	allowed, _ := privileged.ParsePolicy([]byte("allow_compliance: true\n"))
	for name, tc := range map[string]struct {
		policy privileged.Policy
		ok     bool
	}{
		"no file":       {privileged.DefaultPolicy(), true},
		"file, allowed": {allowed, true},
		"file, refused": {refused, false},
	} {
		t.Run(name, func(t *testing.T) {
			withHostPolicy(t, tc.policy)
			if err := localPolicyCheck(&privileged.Request{Op: privileged.OpComplianceInstall}); (err == nil) != tc.ok {
				t.Errorf("compliance install: %v, want allowed %v", err, tc.ok)
			}
		})
	}
}

func TestLoadWindowsPolicyRecordsWhetherTheFileExists(t *testing.T) {
	labelled := func() (bool, error) { return true, nil }
	missing := func() ([]byte, error) { return nil, fs.ErrNotExist }
	if p, _ := loadWindowsPolicy(missing, labelled); p.FromFile {
		t.Fatalf("no policy.yaml on Windows must keep today's behaviour: %+v", p)
	}
	present := func() ([]byte, error) { return []byte("allow_compliance: false\n"), nil }
	p, _ := loadWindowsPolicy(present, labelled)
	if !p.FromFile || p.CheckLocal(&privileged.Request{Op: privileged.OpComplianceInstall}) == nil {
		t.Fatalf("a Windows policy.yaml with allow_compliance: false must refuse: %+v", p)
	}
	unlabelled := func() (bool, error) { return false, nil }
	if p, _ := loadWindowsPolicy(present, unlabelled); !p.FromFile || p.CheckLocal(&privileged.Request{Op: privileged.OpComplianceInstall}) == nil {
		t.Fatalf("an untrusted Windows policy.yaml is report-only and must refuse: %+v", p)
	}
	unreadable := func() ([]byte, error) { return nil, errors.New("denied") }
	if p, _ := loadWindowsPolicy(unreadable, labelled); !p.FromFile {
		t.Fatalf("an unreadable policy.yaml still exists: %+v", p)
	}
}
