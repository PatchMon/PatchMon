package context

import (
	stdctx "context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
)

type oneContext struct{}

func (oneContext) Entries(stdctx.Context) ([]*Entry, error) {
	return []*Entry{{ID: "c", Host: "ctx1.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/c"}}, nil
}
func (oneContext) CustomDomains(stdctx.Context) ([]CustomDomain, []string, error) {
	return nil, nil, nil
}

func TestTheHooksAreEmptyWithoutAnEngine(t *testing.T) {
	setProcess(t, false, false)
	bg := stdctx.Background()
	var plain *PoolCache
	reg, err := NewRegistryFromSource(bg, oneContext{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cloud := NewPoolCache(reg, &config.Config{}, 0, nil)
	if reg.workspaces != nil || cloud.open != nil {
		t.Errorf("Cloud: workspaces %v, another way to open pools %v", reg.workspaces != nil, cloud.open != nil)
	}
	for name, pools := range map[string]*PoolCache{"plain": plain, "Cloud": cloud} {
		ws := pools.Workspaces()
		if ws != nil || WithMain(bg, ws) != bg {
			t.Errorf("%s: there are workspaces", name)
		}
	}
	if got := WorkspaceInOrigins(bg, "https://ctx1.example.test"); got != "" {
		t.Errorf("an origin of a workspace: %q", got)
	}
	if got := PayloadHost(bg, "patch.example.test"); got != "patch.example.test" {
		t.Errorf("the host of a job: %q", got)
	}
	if suspended, err := reg.Suspended(bg); err != nil || suspended != nil {
		t.Errorf("suspended: %v %v", suspended, err)
	}
	if KindOf(bg) != KindPlain || KindOf(WithEntry(bg, reg.GetByHost("ctx1.example.test"))) != KindCloud {
		t.Error("the kinds changed")
	}
}
