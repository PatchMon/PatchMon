//go:build !windows

package privileged

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"patchmon-agent/internal/hypervisor"
)

const helperCreate = `{"op":"guest.snapshot_create","guest":{"external_id":"104","kind":"vm","hardware_uuid":"5b0c0f5e-0d0b-4f0e-9a55-3f1f4c1f7f10","platform_uid":"k2v9x0q7m4c8b1z6t3ha","macs":["bc:24:11:aa:bb:cc"]},"snapshot":{"name":"patchmon-20261230T0200-1a2b3c4d","ref":"","run_id":"1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d","taken_at":"","delete_after":"2027-01-02T02:00:00Z"}}`

var guestOps = []string{OpGuestReadProof, OpGuestCheck, OpGuestSnapshotCreate, OpGuestSnapshotStatus, OpGuestSnapshotDelete}

func TestGuestRequestValidation(t *testing.T) {
	if _, err := ReadRequest(strings.NewReader(helperCreate + "\n")); err != nil {
		t.Fatalf("the contract's request: %v", err)
	}
	for _, r := range [][2]string{
		{`"104"`, `"1 04"`}, {`"104"`, `"104;id"`}, {`"104"`, `"../104"`}, {`"104"`, `""`}, {`"104"`, `104`},
		{`"kind":"vm"`, `"kind":"qemu"`}, {`"kind":"vm"`, `"kind":"vm","node":"pve2"`},
		{`"5b0c0f5e-0d0b-4f0e-9a55-3f1f4c1f7f10"`, `"$(id)"`}, {`"5b0c0f5e-0d0b-4f0e-9a55-3f1f4c1f7f10"`, `"5b0c0f5e-0d0b-4f0e-9a55-3f1f4c1f7f10\n"`},
		{`"k2v9x0q7m4c8b1z6t3ha"`, `"a b"`}, {`"bc:24:11:aa:bb:cc"`, `"--x"`},
		{`["bc:24:11:aa:bb:cc"]`, `["` + strings.Repeat(`bc:24:11:aa:bb:cc","`, 32) + `bc:24:11:aa:bb:cc"]`},
		{`patchmon-20261230T0200-1a2b3c4d`, `current`}, {`patchmon-20261230T0200-1a2b3c4d`, `patchmon-20261230T0200-1a2b3c4d\n`},
		{`patchmon-20261230T0200-1a2b3c4d`, `patchmon-20261230T0200-1a2b3c4d --force 1`}, {`patchmon-20261230T0200-1a2b3c4d`, `PATCHMON-20261230T0200-1a2b3c4d`},
		{`"ref":""`, `"ref":"x"`}, {`"taken_at":""`, `"taken_at":"2026-12-30T02:00:14Z"`},
		{`"delete_after":"2027-01-02T02:00:00Z"`, `"delete_after":"soon"`}, {`"delete_after":"2027-01-02T02:00:00Z"`, `"delete_after":""`},
		{`"delete_after":"2027-01-02T02:00:00Z"`, `"delete_after":"2027-01-02T02:00:00Z","force":true`},
		{`"1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"`, `"1a2b3c4d\npatchmon-run: x"`},
		{`guest.snapshot_create`, `guest.snapshot_delete`}, {`guest.snapshot_create`, `guest.check`}, {`guest.snapshot_create`, `guest.list`},
		{`guest.snapshot_create`, `pkg.patch`}, {`guest.snapshot_create`, `system.reboot`}, {`guest.snapshot_create`, `guest.snapshot_rollback`},
		{`{"op"`, `{"delay_seconds":5,"op"`},
	} {
		if !strings.Contains(helperCreate, r[0]) {
			t.Fatalf("%q is not in the request", r[0])
		}
		if _, err := ReadRequest(strings.NewReader(strings.Replace(helperCreate, r[0], r[1], 1) + "\n")); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%s in place of %s: %v", r[1], r[0], err)
		}
	}
	for _, op := range guestOps {
		if err := (&Request{Op: op}).Validate(); err == nil {
			t.Errorf("%s without a guest", op)
		}
		if got, want := (&Request{Op: op}).Mutating(), op == OpGuestSnapshotCreate || op == OpGuestSnapshotDelete; got != want {
			t.Errorf("%s mutating: %t", op, got)
		}
	}
}

func TestGuestSnapshotPolicy(t *testing.T) {
	cases := []struct {
		yaml    string
		ok      bool
		percent int
	}{
		{"", false, 85},
		{"mode: full\n", false, 85},
		{"allow_guest_snapshots: true\n", true, 85},
		{"allow_guest_snapshots: true\nguest_snapshot_max_used_percent: 50\n", true, 50},
		{"allow_guest_snapshots: true\nguest_snapshot_max_used_percent: 95\n", true, 95},
		{"allow_guest_snapshots: true\nguest_snapshot_max_used_percent: 96\n", false, 85},
		{"allow_guest_snapshots: true\nguest_snapshot_max_used_percent: 49\n", false, 85},
		{"allow_guest_snapshots: true\nguest_snapshot_max_used_percent: 80.5\n", false, 85},
		{"allow_guest_snapshots: true\nguest_snapshot_max_used_percent: \"80\"\n", false, 85},
		{"allow_guest_snapshots: true\nguest_snapshot_max_used_percent: true\n", false, 85},
		{"allow_guest_snapshots: yes please\n", false, 85},
		{"mode: security-only\nallow_guest_snapshots: true\n", true, 85},
		{"mode: report-only\nallow_guest_snapshots: true\n", false, 85},
		{"allow_guest_snapshots: true\nallow_guest_inventory: false\n", true, 85},
		{string(DefaultPolicyYAML(false, false)), false, 85},
	}
	for _, c := range cases {
		p, _ := ParsePolicy([]byte(c.yaml))
		for _, op := range guestOps {
			if err := p.Check(&Request{Op: op}); (err == nil) != c.ok {
				t.Errorf("%q %s: %v", c.yaml, op, err)
			}
		}
		if e := p.Effective(true); e.AllowGuestSnapshots != c.ok || e.GuestSnapshotMaxUsedPercent != c.percent {
			t.Errorf("%q: reported %+v", c.yaml, e)
		}
	}
	if DefaultPolicy().CheckGuestSnapshots() == nil {
		t.Error("snapshots are off without a policy.yaml")
	}
}

func TestHelperPassesReasonCodes(t *testing.T) {
	h := func(context.Context, *Request, Grant, io.Writer, io.Writer) (any, error) {
		return nil, hypervisor.Errorf(hypervisor.CodeStorageTooFull, "full")
	}
	th := startHelper(t, "", 4242, h)
	_, err := Client{Path: th.path}.Run(context.Background(), &Request{Op: OpGuestList}, nil, nil)
	if hypervisor.CodeOf(err, "") != hypervisor.CodeStorageTooFull || err.Error() != "full" {
		t.Errorf("%v", err)
	}
}
