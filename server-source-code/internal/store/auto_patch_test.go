package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/google/uuid"
)

func TestDueSlot(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	all := "0,1,2,3,4,5,6"
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, berlin)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct {
		name, days, clock, now, want string
	}{
		{"before", all, "03:00", "2026-11-30 02:59", ""},
		{"exactly", all, "03:00", "2026-11-30 03:00", "2026-11-30 03:00"},
		{"last minute", all, "03:00", "2026-11-30 03:30", "2026-11-30 03:00"},
		{"too late", all, "03:00", "2026-11-30 03:31", ""},
		{"across midnight", "0", "23:50", "2026-11-30 00:10", "2026-11-29 23:50"},
		{"across midnight, wrong day", "1", "23:50", "2026-11-30 00:10", ""},
		{"wrong day", "0", "03:00", "2026-11-30 03:00", ""},
		{"no days", "", "03:00", "2026-11-30 03:00", ""},
		{"no time", all, "", "2026-11-30 03:00", ""},
		{"across a month end", all, "23:50", "2026-12-01 00:10", "2026-11-30 23:50"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := AutoPatchConfig{Enabled: true, Days: tc.days, Time: tc.clock}
			got, ok := c.DueSlot(at(tc.now).UTC(), berlin, 30*time.Minute)
			if ok != (tc.want != "") || (ok && !got.Equal(at(tc.want))) {
				t.Fatalf("got %v %v, want %q", got, ok, tc.want)
			}
			c.Enabled = false
			if _, ok := c.DueSlot(at(tc.now).UTC(), berlin, 30*time.Minute); ok {
				t.Fatal("a disabled schedule is due")
			}
		})
	}

	// 02:30 happens twice on 2026-10-25. Every minute of that night maps to one slot.
	c := AutoPatchConfig{Enabled: true, Days: all, Time: "02:30"}
	seen := map[time.Time]bool{}
	for m := range 240 {
		if slot, ok := c.DueSlot(time.Date(2026, 10, 24, 23, m, 0, 0, time.UTC), berlin, 30*time.Minute); ok {
			seen[slot] = true
		}
	}
	if len(seen) != 1 {
		t.Fatalf("the repeated hour has %d slots, want 1", len(seen))
	}
}

func TestAutoPatchChange(t *testing.T) {
	base := AutoPatchConfig{Days: "1", Time: "03:00", StaggerMinutes: 10}
	p := func(s string) *string { return &s }
	n := func(i int32) *int32 { return &i }
	on := true
	for _, tc := range []struct {
		name string
		ch   AutoPatchChange
		want AutoPatchConfig
		bad  bool
	}{
		{"nothing sent", AutoPatchChange{}, base, false},
		{"days are sorted and unique", AutoPatchChange{Days: p(" 6,0, 6")}, AutoPatchConfig{Days: "0,6", Time: "03:00", StaggerMinutes: 10}, false},
		{"one digit hour is padded", AutoPatchChange{Time: p("3:05")}, AutoPatchConfig{Days: "1", Time: "03:05", StaggerMinutes: 10}, false},
		{"cleared while off", AutoPatchChange{Days: p(""), Time: p("")}, AutoPatchConfig{StaggerMinutes: 10}, false},
		{"cleared days while on", AutoPatchChange{Enabled: &on, Days: p("")}, base, true},
		{"cleared time while on", AutoPatchChange{Enabled: &on, Time: p("")}, base, true},
		{"day out of range", AutoPatchChange{Days: p("7")}, base, true},
		{"day missing", AutoPatchChange{Days: p("1,,2")}, base, true},
		{"trailing junk", AutoPatchChange{Time: p("03:00x")}, base, true},
		{"hour out of range", AutoPatchChange{Time: p("24:00")}, base, true},
		{"no gap", AutoPatchChange{StaggerMinutes: n(0)}, base, true},
		{"largest gap", AutoPatchChange{StaggerMinutes: n(240)}, AutoPatchConfig{Days: "1", Time: "03:00", StaggerMinutes: 240}, false},
		{"gap too long", AutoPatchChange{StaggerMinutes: n(241)}, base, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.ch.apply(base)
			var invalid AutoPatchInputError
			if tc.bad != errors.As(err, &invalid) {
				t.Fatalf("error = %v, want refusal %v", err, tc.bad)
			}
			if !tc.bad && got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAutoPatchPolicyLifecycle(t *testing.T) {
	ctx := context.Background()
	s := NewPatchPoliciesStore(pgtest.Open(t))
	p := func(v string) *string { return &v }
	on, off := true, false

	if _, err := s.Create(ctx, PatchPolicyFields{Name: "bad", PatchDelayType: "immediate"}, AutoPatchChange{Enabled: &on}); err == nil {
		t.Fatal("a schedule without days was saved")
	}
	all, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range all {
		if x.Name == "bad" {
			t.Fatal("a refused policy was left behind")
		}
	}

	pol, err := s.Create(ctx, PatchPolicyFields{Name: "ap-" + uuid.NewString(), PatchDelayType: "immediate"},
		AutoPatchChange{Enabled: &on, Days: p("0,1,2,3,4,5,6"), Time: p("03:00"), AutoReboot: &on})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Delete(ctx, pol.ID) })
	if pol.AutoPatchStaggerMinutes != DefaultAutoPatchStaggerMinutes {
		t.Fatalf("stagger = %d", pol.AutoPatchStaggerMinutes)
	}
	past := time.Now().Add(-time.Minute)
	if ok, err := s.ClaimAutoPatchSlot(ctx, pol, past); err != nil || ok {
		t.Fatalf("a slot from before the schedule was saved started: %v %v", ok, err)
	}
	slot := time.Now().Truncate(time.Minute).Add(time.Minute)
	if ok, err := s.ClaimAutoPatchSlot(ctx, pol, slot); err != nil || !ok {
		t.Fatalf("first claim: %v %v", ok, err)
	}
	if ok, _ := s.ClaimAutoPatchSlot(ctx, pol, slot); ok {
		t.Fatal("a slot was claimed twice")
	}

	// An older client sends none of the new fields: the schedule and its slot stay.
	before, after, err := s.Update(ctx, pol.ID, PatchPolicyFields{Name: pol.Name + "x", PatchDelayType: "immediate"}, AutoPatchChange{})
	if err != nil {
		t.Fatal(err)
	}
	if AutoPatchConfigOf(before) != AutoPatchConfigOf(after) || after.Name == before.Name {
		t.Fatalf("before %+v after %+v", before, after)
	}
	if ok, _ := s.ClaimAutoPatchSlot(ctx, after, slot); ok {
		t.Fatal("renaming a policy reopened its slot")
	}
	// A schedule changed between reading and claiming must not start.
	if _, _, err := s.Update(ctx, pol.ID, PatchPolicyFields{Name: pol.Name, PatchDelayType: "immediate"}, AutoPatchChange{Time: p("04:00")}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ClaimAutoPatchSlot(ctx, after, time.Now().Add(time.Hour)); ok {
		t.Fatal("a slot of the old schedule was claimed")
	}
	_, after, err = s.Update(ctx, pol.ID, PatchPolicyFields{Name: pol.Name, PatchDelayType: "immediate"}, AutoPatchChange{Enabled: &off})
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ClaimAutoPatchSlot(ctx, after, time.Now().Add(2*time.Hour)); ok {
		t.Fatal("a disabled policy was claimed")
	}
	if b, a, err := s.Update(ctx, uuid.NewString(), PatchPolicyFields{Name: "x", PatchDelayType: "immediate"}, AutoPatchChange{}); b != nil || a != nil || err != nil {
		t.Fatalf("missing policy: %v %v %v", b, a, err)
	}
}
