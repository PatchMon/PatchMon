package handler

import "testing"

func TestWhatScopesCanStart(t *testing.T) {
	for _, c := range []struct {
		scopes        map[string][]string
		patch, reboot bool
	}{
		{nil, false, false},
		{map[string][]string{"host": {"get", "put", "patch", "update", "delete"}}, false, false},
		{map[string][]string{"patching": {"get", "dry_run", "stop"}, "reboot": {"get"}}, false, false},
		{map[string][]string{"patching": {" run"}}, true, false},
		{map[string][]string{"reboot": {"run"}}, false, true},
	} {
		if p, r := scopesCanPatch(c.scopes), scopesCanReboot(c.scopes); p != c.patch || r != c.reboot {
			t.Errorf("%v: patch %v, reboot %v", c.scopes, p, r)
		}
	}
}
