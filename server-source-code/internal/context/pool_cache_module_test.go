package context

import "testing"

func TestHasModuleOfAnEntry(t *testing.T) {
	s := func(v string) *string { return &v }
	for _, tc := range []struct {
		modules *string
		want    bool
	}{
		{nil, true}, {s(""), true}, {s("*"), true},
		{s("docker, patching_policies"), true}, {s("docker"), false}, {s("patching_policies_x"), false},
	} {
		if got := (&Entry{Modules: tc.modules}).hasModule("patching_policies"); got != tc.want {
			t.Errorf("modules %v: got %v", tc.modules, got)
		}
	}
	var none *PoolCache
	if !none.HostHasModule("", "x") || none.HostHasModule("tenant.example", "x") {
		t.Error("only the default database is unrestricted without a registry")
	}
}
