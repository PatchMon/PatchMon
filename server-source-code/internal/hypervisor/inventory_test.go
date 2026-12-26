package hypervisor

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func parseInventory(raw []byte) (*Inventory, error) {
	var m InventoryMessage
	if err := InventoryShape.Decode(raw, &m); err != nil {
		return nil, err
	}
	return m.Accept()
}

func TestParseInventoryFixtures(t *testing.T) {
	for name, guests := range map[string]int{"inventory.json": 3, "inventory_snapshots_allowed.json": 3, "inventory_not_allowed.json": 0} {
		inv, err := parseInventory(fixture(t, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(inv.Guests) != guests {
			t.Errorf("%s: %d guests, want %d", name, len(inv.Guests), guests)
		}
	}
	inv, _ := parseInventory(fixture(t, "inventory_snapshots_allowed.json"))
	if s := inv.Guests[0].Snapshot; s == nil || !s.Supported || s.Storage[0].Name != "local-lvm" {
		t.Errorf("snapshot = %+v", s)
	}
}

func TestParseInventoryRefuses(t *testing.T) {
	mutate := func(change func(inv map[string]any, guest map[string]any)) []byte {
		var inv map[string]any
		if err := json.Unmarshal(fixture(t, "inventory.json"), &inv); err != nil {
			t.Fatal(err)
		}
		change(inv, inv["guests"].([]any)[0].(map[string]any))
		b, _ := json.Marshal(inv)
		return b
	}
	set := func(key string, v any) []byte {
		return mutate(func(inv, _ map[string]any) { inv[key] = v })
	}
	setGuest := func(key string, v any) []byte {
		return mutate(func(_, g map[string]any) { g[key] = v })
	}
	macs := make([]string, 33)
	for i := range macs {
		macs[i] = fmt.Sprintf("bc:24:11:00:00:%02x", i)
	}
	for name, raw := range map[string][]byte{
		"not json":              []byte("{"),
		"platform case":         set("platform", "Proxmox"),
		"empty cluster key":     set("cluster_key", ""),
		"cluster key character": set("cluster_key", "id:a b"),
		"long cluster key":      set("cluster_key", strings.Repeat("a", 129)),
		"long node name":        set("node_name", strings.Repeat("n", 101)),
		"control in version":    set("version", "9\n"),
		"guests while off":      set("inventory_allowed", false),
		"kind":                  setGuest("kind", "pod"),
		"state":                 setGuest("state", "asleep"),
		"external id":           setGuest("external_id", "10;4"),
		"duplicate external id": setGuest("external_id", "112"),
		"upper case uuid":       setGuest("hardware_uuid", "5B0C0F5E-0D0B-4F0E-9A55-3F1F4C1F7F10"),
		"upper case mac":        setGuest("macs", []string{"BC:24:11:AA:BB:CC"}),
		"too many macs":         setGuest("macs", macs),
		"container with uuid":   setGuest("kind", "container"),
	} {
		if _, err := parseInventory(raw); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestInventoryListsAreCountedBeforeTheyAreDecoded(t *testing.T) {
	list := func(open, entry, end string, n int) string {
		return open + strings.TrimSuffix(strings.Repeat(entry+",", n), ",") + end
	}
	for _, entry := range []string{`{}`, `0`, `""`, `null`, `[]`} {
		for _, tc := range []struct {
			list, open, end string
			most            int
		}{
			{"guests", `{"guests":[`, `]}`, 2000},
			{"guests.macs", `{"guests":[{"macs":[`, `]}]}`, 64000},
			{"guests.snapshot.storage", `{"guests":[{"snapshot":{"storage":[`, `]}}]}`, 16000},
		} {
			_, err := parseInventory([]byte(list(tc.open, entry, tc.end, tc.most+1)))
			var limit *jsonlimit.LimitError
			if !errors.As(err, &limit) || limit.List != tc.list || limit.Max != tc.most {
				t.Errorf("%d entries %s in %s: %v", tc.most+1, entry, tc.list, err)
			}
			if _, err = parseInventory([]byte(list(tc.open, entry, tc.end, tc.most))); err == nil || errors.As(err, &limit) {
				t.Errorf("%d entries %s in %s: %v", tc.most, entry, tc.list, err)
			}
		}
	}
}

func TestTheLargestGuestListIsAccepted(t *testing.T) {
	var inv map[string]any
	if err := json.Unmarshal(fixture(t, "inventory_snapshots_allowed.json"), &inv); err != nil {
		t.Fatal(err)
	}
	guests := make([]map[string]any, MaxGuests)
	for i := range guests {
		guests[i] = map[string]any{"external_id": fmt.Sprint(100 + i), "kind": "vm", "state": "running", "macs": []string{fmt.Sprintf("bc:24:11:00:%02x:%02x", i>>8, i&255)}}
	}
	inv["guests"] = guests
	raw, _ := json.Marshal(inv)
	if got, err := parseInventory(raw); err != nil || len(got.Guests) != MaxGuests {
		t.Errorf("%d guests: %v", MaxGuests, err)
	}
}

func TestParseInventoryCleans(t *testing.T) {
	raw := strings.Replace(string(fixture(t, "inventory_snapshots_allowed.json")), `"allowed": true`, `"allowed": false`, 1)
	raw = strings.Replace(raw, `"db-01"`, `"\u0000<b>db</b>\u001b\n`+strings.Repeat("x", 300)+`"`, 1)
	inv, err := parseInventory([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	g := inv.Guests[0]
	if !strings.HasPrefix(g.Name, "<b>db</b>x") || len([]rune(g.Name)) != 255 {
		t.Errorf("name = %q", g.Name)
	}
	if g.Snapshot != nil {
		t.Error("snapshot details kept while snapshots are not allowed")
	}
}

func TestInventoryDropsRepeatedMACsAndInvisibleCharacters(t *testing.T) {
	var inv map[string]any
	if err := json.Unmarshal(fixture(t, "inventory.json"), &inv); err != nil {
		t.Fatal(err)
	}
	g := inv["guests"].([]any)[0].(map[string]any)
	g["name"] = "\u202egnp.exe\u200b"
	inv["node_name"], inv["version"], inv["id_label"] = "pve\u202e1", "9\u202e.2", "VM\u202eID"
	same := make([]string, 32)
	for i := range same {
		same[i] = "bc:24:11:aa:bb:cc"
	}
	g["macs"] = same
	raw, _ := json.Marshal(inv)
	got, err := parseInventory(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "9.2" || got.IDLabel != "VMID" {
		t.Errorf("version %q, label %q", got.Version, got.IDLabel)
	}
	if got.Guests[0].Name != "gnp.exe" || got.NodeName != "pve1" || len(got.Guests[0].MACs) != 1 {
		t.Errorf("name %q on %q with %d MACs", got.Guests[0].Name, got.NodeName, len(got.Guests[0].MACs))
	}
}

func TestNoLongerAHypervisor(t *testing.T) {
	if _, err := parseInventory([]byte(`{"hypervisor": false}`)); !errors.Is(err, ErrNotAHypervisor) {
		t.Errorf("the message: %v", err)
	}
	for _, raw := range []string{`{"hypervisor": true}`, strings.Replace(string(fixture(t, "inventory.json")), "{", `{"hypervisor": false,`, 1)} {
		if _, err := parseInventory([]byte(raw)); err == nil || errors.Is(err, ErrNotAHypervisor) {
			t.Errorf("%.40s: %v", raw, err)
		}
	}
}

func TestFixturesAreValidJSON(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.json")
	if len(files) < 50 {
		t.Fatalf("%d fixtures", len(files))
	}
	for _, f := range files {
		if !json.Valid(fixture(t, filepath.Base(f))) {
			t.Errorf("%s is not valid JSON", f)
		}
	}
}
