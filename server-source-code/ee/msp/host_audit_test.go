package msp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type actorCheck struct{ id string }

func (c actorCheck) Before(ctx context.Context, q *db.Queries) error {
	return q.SetAuditActor(ctx, c.id)
}
func (actorCheck) After(context.Context, *db.Queries) error { return nil }

type hostEntry struct {
	user, HostID, Source string
	Token                string `json:"enrolment_token_id"`
	Added, Removed       []struct {
		ClientID    string `json:"client_id"`
		HostGroupID string `json:"host_group_id"`
	}
}

func (x *mspRig) hosts(n int) (ids []string) {
	x.t.Helper()
	prefix := uuid.NewString()[:8]
	x.exec(`INSERT INTO hosts (id, machine_id, friendly_name, os_type, os_version, api_id, api_key, status, last_update, created_at, updated_at)
		SELECT $1 || n, $1 || n, 'host ' || n, 'linux', '1', $1 || n, $1 || n, 'active', NOW(), NOW(), NOW() FROM generate_series(1, $2::int) n`, prefix, n)
	for i := range n {
		ids = append(ids, fmt.Sprint(prefix, i+1))
	}
	return ids
}

// hostEntries returns the new entries since the last call.
func (x *mspRig) hostEntries() (out []hostEntry) {
	x.t.Helper()
	ctx := context.Background()
	rows, err := x.d.Raw(ctx, `SELECT COALESCE(user_id, ''), details FROM audit_logs WHERE event = 'msp_client_hosts_changed' ORDER BY created_at, id`)
	if err != nil {
		x.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var e hostEntry
		var details string
		if err := rows.Scan(&e.user, &details); err != nil {
			x.t.Fatal(err)
		}
		raw := map[string]any{}
		if err := json.Unmarshal([]byte(details), &raw); err != nil {
			x.t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(details), &e); err != nil {
			x.t.Fatal(err)
		}
		e.HostID, _ = raw["host_id"].(string)
		out = append(out, e)
	}
	x.exec(`DELETE FROM audit_logs WHERE event = 'msp_client_hosts_changed'`)
	return out
}

func (e hostEntry) moves() string {
	var out []string
	for _, a := range e.Added {
		out = append(out, "+"+a.HostGroupID)
	}
	for _, r := range e.Removed {
		out = append(out, "-"+r.HostGroupID)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestMovingAHostInOrOutOfAClientIsRecordedOnce(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	hosts := store.NewHostsStore(x.d)
	acme1, acme2, beta, plain := x.group("acme one"), x.group("acme two"), x.group("beta"), x.group("plain")
	h := x.hosts(1)[0]
	set := func(groups ...string) {
		t.Helper()
		if err := hosts.SetHostGroupsChecked(ctx, []string{h}, groups, actorCheck{x.boss.ID}); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(what, moves string) {
		t.Helper()
		got := x.hostEntries()
		if moves == "" {
			if len(got) != 0 {
				t.Errorf("%s: %+v, want no entry", what, got)
			}
			return
		}
		if len(got) != 1 || got[0].moves() != moves || got[0].HostID != h || got[0].user != x.boss.ID || got[0].Source != "user" {
			t.Errorf("%s: %+v, want one entry by %s with %s", what, got, x.boss.ID, moves)
		}
	}
	set(acme1, plain)
	expect("a server without clients", "")
	x.client("Acme", acme1, acme2)
	x.client("Beta", beta)
	x.hostEntries()
	set(acme1, plain)
	expect("saved without a change", "")
	set(acme1)
	expect("out of a group without a client", "")
	set(acme1, acme2)
	expect("into a second group", "+"+acme2)
	set(beta, plain)
	want := []string{"+" + beta, "-" + acme1, "-" + acme2}
	slices.Sort(want)
	expect("from one client to another", strings.Join(want, " "))
	set()
	expect("out of every group", "-"+beta)

	set(acme1, beta)
	x.hostEntries()
	tx, err := x.d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM host_group_memberships WHERE host_id = $1`, []any{h}},
		{`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('back1', $1, $2)`, []any{h, acme1}},
		{`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('back2', $1, $2)`, []any{h, beta}},
	} {
		if _, err := tx.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	expect("every row deleted and inserted again", "")

	x.exec(`DELETE FROM host_group_memberships WHERE host_id = $1 AND host_group_id = $2`, h, beta)
	if got := x.hostEntries(); len(got) != 1 || got[0].user != "" || got[0].Source != "unknown" || got[0].Token != "" {
		t.Errorf("nobody named: %+v", got)
	}
	if err := store.NewHostGroupsStore(x.d).DeleteChecked(ctx, acme2, nil); err != nil {
		t.Fatal(err)
	}
	x.exec(`DELETE FROM hosts WHERE id = $1`, h)
	expect("the host or the group is deleted", "")
}

func TestAHostThatEnrolsIntoAClientNamesItsToken(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	g := x.group("acme")
	x.client("Acme", g)
	if err := store.NewAutoEnrollmentStore(x.d).Create(ctx, db.CreateAutoEnrollmentTokenParams{ID: "tok", TokenName: "t", TokenKey: "k", TokenSecret: "s", CreatedByUserID: &x.boss.ID, IsActive: true,
		MaxHostsPerDay: 10, AllowedIpRanges: []string{}, UpdatedAt: pgtime.Now()}); err != nil {
		t.Fatal(err)
	}
	token, machine := "tok", "m"
	h := &models.Host{MachineID: &machine, FriendlyName: "new", OSType: "linux", OSVersion: "1", Status: "pending", ApiID: "a", ApiKey: "k", EnrolmentTokenID: &token}
	if err := store.NewHostsStore(x.d).CreateWithGroups(ctx, h, []string{g}, nil); err != nil {
		t.Fatal(err)
	}
	if got := x.hostEntries(); len(got) != 1 || got[0].Source != "enrolment_token" || got[0].Token != "tok" || got[0].user != "" || got[0].moves() != "+"+g || got[0].HostID != h.ID {
		t.Errorf("%+v", got)
	}
}

func TestAMoveThatCannotBeRecordedDoesNotHappen(t *testing.T) {
	x := newMSPRig(t)
	g := x.group("acme")
	x.client("Acme", g)
	h := x.hosts(1)[0]
	x.exec(`ALTER TABLE audit_logs ADD CONSTRAINT no_more CHECK (event <> 'msp_client_hosts_changed')`)
	if err := store.NewHostsStore(x.d).SetHostGroupsChecked(context.Background(), []string{h}, []string{g}, actorCheck{x.boss.ID}); err == nil {
		t.Error("the move was accepted")
	}
	if n := x.text(`SELECT COUNT(*) FROM host_group_memberships`); n != "0" {
		t.Errorf("%s memberships", n)
	}
}

func TestMovingAThousandHostsAtOnce(t *testing.T) {
	ctx := context.Background()
	x := newMSPRig(t)
	hosts := store.NewHostsStore(x.d)
	ids := x.hosts(1000)
	move := func(group string) time.Duration {
		t.Helper()
		start := time.Now()
		if err := hosts.SetHostGroupsChecked(ctx, ids, []string{group}, actorCheck{x.boss.ID}); err != nil {
			t.Fatal(err)
		}
		return time.Since(start)
	}
	best := func(a, b string) time.Duration {
		out := time.Hour
		for range 2 {
			out = min(out, move(a), move(b))
		}
		return out
	}
	p1, p2, acme, beta := x.group("p1"), x.group("p2"), x.group("acme"), x.group("beta")
	without, noClients := time.Hour, time.Hour
	for range 3 {
		x.exec(`ALTER TABLE host_group_memberships DISABLE TRIGGER host_group_memberships_audit_client`)
		without = min(without, best(p1, p2))
		x.exec(`ALTER TABLE host_group_memberships ENABLE TRIGGER host_group_memberships_audit_client`)
		noClients = min(noClients, best(p1, p2))
	}
	x.client("Acme", acme)
	x.client("Beta", beta)
	x.hostEntries()
	mapped := best(acme, beta)
	t.Logf("1,000 hosts moved: %s without the trigger, %s on a server without clients, %s from one client to another", without, noClients, mapped)
	if n := len(x.hostEntries()); n != 4000 {
		t.Errorf("%d entries for four moves of 1,000 hosts", n)
	}
	if mapped > 10*time.Second {
		t.Errorf("the move took %s", mapped)
	}
}

func TestDeletingAClientsGroupIsRecordedForEveryHost(t *testing.T) {
	ctx := context.Background()
	for _, first := range []string{"host_group_memberships", "msp_client_groups"} {
		t.Run(first+" first", func(t *testing.T) {
			x := newMSPRig(t)
			hosts, groups := store.NewHostsStore(x.d), store.NewHostGroupsStore(x.d)
			alpha, beta, plain := x.group("alpha"), x.group("beta"), x.group("plain")
			acme := x.client("Acme", alpha)
			x.client("Beta", beta)
			h := x.hosts(3)
			for host, in := range map[string][]string{h[0]: {alpha, beta}, h[1]: {beta, plain}, h[2]: {alpha, plain}} {
				if err := hosts.SetHostGroupsChecked(ctx, []string{host}, in, actorCheck{x.boss.ID}); err != nil {
					t.Fatal(err)
				}
			}
			x.hostEntries()
			x.exec(`ALTER TRIGGER "` + x.text(`SELECT tgname FROM pg_trigger WHERE tgrelid = 'host_groups'::regclass AND tgconstrrelid = $1::regclass AND tgfoid = '"RI_FKey_cascade_del"'::regproc`, first) + `" ON host_groups RENAME TO "A_first"`)

			before := x.visibleHosts(acme.ID)
			if err := groups.DeleteChecked(ctx, beta, actorCheck{x.boss.ID}); err != nil {
				t.Fatal(err)
			}
			if after := x.visibleHosts(acme.ID); before != 1 || after != 2 {
				t.Fatalf("the other client saw %d hosts and sees %d, want 1 and 2", before, after)
			}
			if n := x.text(`SELECT COUNT(*) FROM audit_logs WHERE event = 'msp_client_hosts_changed' AND details::jsonb->'removed'->0->>'host_group_name' = 'beta' AND details::jsonb->'removed'->0->>'client_name' = 'Beta'`); n != "2" {
				t.Errorf("%s entries name the group and its client, want 2", n)
			}
			got := map[string]hostEntry{}
			for _, e := range x.hostEntries() {
				got[e.HostID] = e
			}
			for _, host := range h[:2] {
				if e := got[host]; e.moves() != "-"+beta || e.user != x.boss.ID || e.Source != "user" {
					t.Errorf("entry %+v, want beta removed by %s", e, x.boss.ID)
				}
			}
			if len(got) != 2 {
				t.Errorf("%d hosts recorded, want 2", len(got))
			}
			if err := groups.DeleteChecked(ctx, plain, actorCheck{x.boss.ID}); err != nil {
				t.Fatal(err)
			}
			if got := x.hostEntries(); len(got) != 0 || x.text(`SELECT COUNT(*) FROM host_group_memberships WHERE host_group_id = $1`, plain) != "0" {
				t.Errorf("a group without a client: %+v", got)
			}
		})
	}
}
