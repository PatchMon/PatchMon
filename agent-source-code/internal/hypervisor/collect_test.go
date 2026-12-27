package hypervisor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
)

type fake struct {
	Provider
	desc              Description
	guests            []Guest
	descErr, listErr  error
	listed, asStorage bool
}

func (f *fake) Describe(context.Context) (Description, error) { return f.desc, f.descErr }

func (f *fake) List(_ context.Context, withStorage bool) ([]Guest, error) {
	f.listed, f.asStorage = true, withStorage
	return f.guests, f.listErr
}

func fixture(t *testing.T, name string) (Inventory, any) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var inv Inventory
	var raw any
	if err := errors.Join(json.Unmarshal(data, &inv), json.Unmarshal(data, &raw)); err != nil {
		t.Fatal(err)
	}
	return inv, raw
}

func TestCollectMatchesTheContract(t *testing.T) {
	for name, c := range map[string]struct{ allowed, snapshots bool }{
		"inventory.json":                   {true, false},
		"inventory_not_allowed.json":       {false, false},
		"inventory_snapshots_allowed.json": {true, true},
	} {
		want, raw := fixture(t, name)
		f := &fake{desc: want.Description, guests: want.Guests}
		if !c.allowed {
			f.guests = []Guest{{ExternalID: "104"}}
		}
		inv, err := Collect(context.Background(), f, c.allowed, SnapshotPolicy{Allowed: c.snapshots, MaxUsedPercent: 85})
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(inv)
		var got any
		_ = json.Unmarshal(data, &got)
		if !reflect.DeepEqual(got, raw) {
			t.Errorf("%s:\n got %s", name, data)
		}
		if f.listed != c.allowed || f.asStorage != c.snapshots {
			t.Errorf("%s: listed %t with storage %t", name, f.listed, f.asStorage)
		}
	}
}

func TestCollectFailsAsAWhole(t *testing.T) {
	boom := errors.New("boom")
	for _, f := range []*fake{{descErr: boom}, {listErr: boom, guests: []Guest{{ExternalID: "104"}}}} {
		if inv, err := Collect(context.Background(), f, true, SnapshotPolicy{}); !errors.Is(err, boom) || inv != nil {
			t.Errorf("got %v, %v: a partial list would mark guests as gone", inv, err)
		}
	}
	inv, err := Collect(context.Background(), &fake{}, true, SnapshotPolicy{})
	if err != nil || inv.Guests == nil {
		t.Errorf("no guests must be an empty list, not null: %v %v", inv, err)
	}
}
