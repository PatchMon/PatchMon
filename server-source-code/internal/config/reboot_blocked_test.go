package config

import "testing"

func TestRebootBlockedHostIDs(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("JWT_SECRET", "x")
	for env, want := range map[string][]string{
		"": {},
		" 32C4123E-AEF7-4A49-A3C8-BD3F59AD0576 ,": {"32c4123e-aef7-4a49-a3c8-bd3f59ad0576"},
		"server04": nil,
		"32c4123e-aef7-4a49-a3c8-bd3f59ad0576,32c4": nil,
	} {
		t.Setenv("REBOOT_BLOCKED_HOST_IDS", env)
		cfg, err := Load()
		if (err != nil) != (want == nil) {
			t.Fatalf("%q: err %v", env, err)
		}
		if err != nil {
			continue
		}
		if len(cfg.RebootBlockedHostIDs) != len(want) || (len(want) == 1 && cfg.RebootBlockedHostIDs[0] != want[0]) {
			t.Fatalf("%q: got %v", env, cfg.RebootBlockedHostIDs)
		}
	}
}
