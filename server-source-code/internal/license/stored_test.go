package license

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestStoredModule(t *testing.T) {
	resetRegistryForTest()
	kr, priv := testKey(t)
	other, _ := testKey(t)
	const day = 24 * time.Hour
	for name, c := range map[string]struct {
		modules []string
		age     time.Duration
		change  string
		keyring bool
		install string
		has     bool
		err     string
	}{
		"no licence":                 {},
		"with the module":            {modules: []string{"core", "msp"}, has: true},
		"in grace":                   {modules: []string{"core", "msp"}, age: 32 * day, has: true},
		"ended":                      {modules: []string{"core", "msp"}, age: 90 * day},
		"client logins only":         {modules: []string{"core", "msp_clients", "macos"}},
		"clock back":                 {modules: []string{"core", "msp"}, change: `UPDATE license_state SET clock_high_water_at = NOW() + interval '5 days'`, err: "clock"},
		"clock back, another module": {modules: []string{"core", "macos"}, change: `UPDATE license_state SET clock_high_water_at = NOW() + interval '5 days'`},
		"signed with another key":    {modules: []string{"core", "msp"}, keyring: true, err: "not valid here"},
		"of another server":          {modules: []string{"core", "msp"}, install: testInstall, err: "wrong_install"},
		"a plan name proves nothing": {modules: []string{"core", "msp"}, change: `UPDATE license_state SET token = 'msp'`, err: "not valid here"},
		"no database":                {modules: []string{"core", "msp"}, change: `ALTER TABLE license_state RENAME TO license_state_gone`, err: "license_state"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			d := pgtest.OpenEmpty(t)
			st := store.NewLicenseStore(d)
			id, err := st.InstallIdentity(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if c.modules != nil {
				p := payload(c.modules, 30)
				p.InstallID = id.InstallID
				if c.install != "" {
					p.InstallID = c.install
				}
				start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour - c.age)
				p.Issued, p.NotBefore, p.Expires, p.TermEnd = start, start, start.Add(30*day), start.Add(30*day)
				exec(t, d, `UPDATE license_state SET source = 'file', token = $1`, sign(t, priv, p))
			}
			if c.change != "" {
				exec(t, d, c.change)
			}
			keys := kr
			if c.keyring {
				keys = other
			}
			has, err := StoredModule(ctx, st, keys, "msp")
			if has != c.has || (err != nil) != (c.err != "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
				t.Fatalf("has %v, err %v", has, err)
			}
		})
	}
}
