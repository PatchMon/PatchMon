//go:build darwin

package vulninv

import (
	"context"
	"errors"
	"testing"
)

const brewInfoJSON = `{"formulae":[
 {"name":"curl","full_name":"curl","tap":"homebrew/core","linked_keg":"8.11.0_1","installed":[{"version":"8.11.0_1"}],"versions":{"stable":"8.12.0"},"pinned":false,"outdated":true},
 {"name":"openssl@3","full_name":"openssl@3","tap":"homebrew/core","linked_keg":"3.4.0","installed":[{"version":"3.4.0"}],"versions":{"stable":"3.4.1"},"pinned":true,"outdated":true},
 {"name":"jq","full_name":"jq","tap":"homebrew/core","linked_keg":"1.7.1","installed":[{"version":"1.7.1"}],"versions":{"stable":"1.8.0"},"pinned":false,"outdated":true}
],"casks":[]}`

const brewOutdatedJSON = `{"formulae":[
 {"name":"curl","installed_versions":["8.11.0_1"],"current_version":"8.12.0_2","pinned":false},
 {"name":"openssl@3","installed_versions":["3.4.0"],"current_version":"3.4.1","pinned":true}
],"casks":[]}`

func fakeBrew(t *testing.T, outdated []byte, outdatedErr error) {
	t.Helper()
	prevStatus, prevRun := brewStatus, brewRun
	t.Cleanup(func() { brewStatus, brewRun = prevStatus, prevRun })
	brewStatus = func() error { return nil }
	brewRun = func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "outdated" {
			return outdated, outdatedErr
		}
		return []byte(brewInfoJSON), nil
	}
}

func candidates(inv *Inventory) map[string]string {
	out := map[string]string{}
	for _, p := range inv.PendingFixCVEs {
		out[p.Package] = p.CandidateVersion
	}
	return out
}

func TestCollectBrewAppliesOutdatedOverlay(t *testing.T) {
	fakeBrew(t, []byte(brewOutdatedJSON), nil)
	st := &darwinState{appByPath: map[string]string{}, formulaPkg: map[string]string{}}
	inv := newInventory("test")
	if err := st.collectBrew(context.Background(), inv); err != nil {
		t.Fatal(err)
	}
	got := candidates(inv)
	if len(got) != 1 || got["curl"] != "8.12.0" {
		t.Fatalf("candidates %v: want only curl at 8.12.0 (openssl@3 pinned, jq not in brew outdated)", got)
	}
	cpe := map[string]string{}
	for _, p := range inv.Packages {
		cpe[p.Name] = p.CPE
	}
	if cpe["curl"] != "cpe:2.3:a:haxx:curl:8.11.0:*:*:*:*:*:*:*" || cpe["openssl@3"] == "" || len(inv.Packages) != 3 {
		t.Fatalf("packages %+v", inv.Packages)
	}
}

func TestCollectBrewFallsBackWhenOutdatedFails(t *testing.T) {
	fakeBrew(t, nil, errors.New("brew outdated: exit status 1"))
	st := &darwinState{appByPath: map[string]string{}, formulaPkg: map[string]string{}}
	inv := newInventory("test")
	if err := st.collectBrew(context.Background(), inv); err == nil {
		t.Fatal("a failed brew outdated was not reported")
	}
	got := candidates(inv)
	if len(got) != 2 || got["curl"] != "8.12.0" || got["jq"] != "1.8.0" {
		t.Fatalf("candidates %v: want the brew info flags for unpinned formulae", got)
	}
}
