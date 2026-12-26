package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func containerList(mac string) *hypervisor.Inventory {
	return &hypervisor.Inventory{Platform: "p", PlatformName: "P", Version: "1", IDLabel: "ID", ClusterKey: "k", NodeName: "n", InventoryAllowed: true,
		Guests: []hypervisor.ReportedGuest{{ExternalID: "112", Kind: "container", Name: "c", State: "running", MACs: []string{mac}}}}
}

func TestHypervisorWritesDoNotWaitForLong(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	s := NewHypervisorsStore(d)
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, updated_at) VALUES ('n', 'n', 'debian', '13', 'n', 'n', NOW())`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, _, err := s.SaveInventory(ctx, "n", containerList("02:00:00:00:00:01"), now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.SaveInventory(ctx, "n", containerList("02:00:00:00:00:01"), now.Add(hypervisor.MinInventoryGap-time.Second)); !errors.Is(err, ErrInventoryTooSoon) {
		t.Errorf("a list 9 seconds after the last: %v", err)
	}

	tx, err := beginLimited(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	var lock, statement string
	if err := tx.QueryRow(ctx, `SELECT current_setting('lock_timeout'), current_setting('statement_timeout')`).Scan(&lock, &statement); err != nil || lock != "5s" || statement != "10s" {
		t.Errorf("limits are %s and %s (%v)", lock, statement, err)
	}
	_ = tx.Rollback(ctx)

	held, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback(ctx) }()
	if err := d.Queries.WithTx(held).LockHypervisorMatching(ctx); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	var wg sync.WaitGroup
	for name, write := range map[string]func() error{
		"a match": func() error { return s.Match(ctx, now, nil) },
		"a list that replaces a guest": func() error {
			_, _, err := s.SaveInventory(ctx, "n", containerList("02:00:00:00:00:02"), now.Add(time.Minute))
			return err
		},
	} {
		wg.Go(func() {
			if err := write(); !errors.Is(err, ErrMatchingBusy) {
				t.Errorf("%s while matching is locked: %v", name, err)
			}
		})
	}
	wg.Wait()
	if took := time.Since(start); took < 4*time.Second || took > 15*time.Second {
		t.Errorf("gave up after %s", took)
	}
}

func TestOnlyChangedAddressesAreLookedUp(t *testing.T) {
	for _, tc := range []struct{ before, now, want string }{
		{"", "", ""},
		{"a b", "b a a", ""},
		{"", "b a", "a b"},
		{"a b", "", "a b"},
		{"a b c", "d b", "a c d"},
		{"c", "a b", "a b c"},
	} {
		if got := strings.Join(inOnlyOne(strings.Fields(tc.before), strings.Fields(tc.now)), " "); got != tc.want {
			t.Errorf("%q to %q: %q, want %q", tc.before, tc.now, got, tc.want)
		}
	}
}
