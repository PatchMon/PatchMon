package policy

import "testing"

func TestHostPurgeLock(t *testing.T) {
	yes := true
	s := &Settings{Version: 1, RunOptions: &RunOptionsDoc{Autoremove: &yes, Purge: &yes}}
	for _, c := range []struct {
		perms     string
		wantPurge bool
	}{
		{`{"mode":"full","allow_package_cleanup":true,"allow_package_purge":false}`, false},
		{`{"mode":"full","allow_package_cleanup":true,"allow_package_purge":true}`, true},
		{`{"mode":"full","allow_package_cleanup":true}`, true},
	} {
		e := Combine(HostLayers{Perms: []byte(c.perms), Default: s})
		if e.RunOptions.Purge != c.wantPurge || !e.RunOptions.Autoremove {
			t.Errorf("%s: %+v", c.perms, e.RunOptions)
		}
		if !c.wantPurge && e.Sources["run_options.purge"].Kind != SourceHostLock {
			t.Errorf("%s: source %+v", c.perms, e.Sources["run_options.purge"])
		}
	}
}
