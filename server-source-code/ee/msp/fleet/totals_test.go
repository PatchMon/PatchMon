package fleet

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

type totalsRig struct {
	t *testing.T
	d *database.DB
}

func newTotalsRig(t *testing.T) *totalsRig {
	t.Helper()
	return &totalsRig{t: t, d: pgtest.OpenEmpty(t)}
}

func (r *totalsRig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.d.Exec(context.Background(), sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

// client makes a client with as many host groups as it is given names.
func (r *totalsRig) client(name string, groups ...string) {
	r.t.Helper()
	id := uuid.NewString()
	r.exec(`INSERT INTO msp_clients (id, name) VALUES ($1, $2)`, id, name)
	for _, g := range groups {
		r.exec(`INSERT INTO host_groups (id, name, created_at, updated_at) VALUES ($1, $1, NOW(), NOW()) ON CONFLICT DO NOTHING`, g)
		r.exec(`INSERT INTO msp_client_groups (host_group_id, client_id) VALUES ($1, $2)`, g, id)
	}
}

func (r *totalsRig) host(age string, updates, security bool, groups ...string) string {
	r.t.Helper()
	id := uuid.NewString()
	r.exec(`INSERT INTO hosts (id, machine_id, friendly_name, os_type, os_version, last_update, status, api_id, api_key, created_at, updated_at)
		VALUES ($1, $1, $1, 'linux', '1', NOW() - $2::interval, 'active', $1, $1, NOW() - $2::interval, NOW())`, id, age)
	for _, g := range groups {
		r.exec(`INSERT INTO host_groups (id, name, created_at, updated_at) VALUES ($1, $1, NOW(), NOW()) ON CONFLICT DO NOTHING`, g)
		r.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1, $2, $3)`, uuid.NewString(), id, g)
	}
	if updates {
		pkg := uuid.NewString()
		r.exec(`INSERT INTO packages (id, name, created_at, updated_at) VALUES ($1, $1, NOW(), NOW())`, pkg)
		r.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, is_security_update, last_checked) VALUES ($1, $2, $3, '1', true, $4, NOW())`, uuid.NewString(), id, pkg, security)
	}
	return id
}

func (r *totalsRig) rows() (ownCounts, []clientRow) {
	r.t.Helper()
	c, err := countOwn(context.Background(), r.d, maxLabels)
	if err != nil {
		r.t.Fatal(err)
	}
	rows, ok := withRest(c.hosts, c.rows)
	if !ok {
		r.t.Fatalf("the clients add up to more than the server: %+v", c)
	}
	return c, rows
}

func TestRowsPerClientAddUpToTheServer(t *testing.T) {
	r := newTotalsRig(t)
	r.client("Acme Bakery", "acme-web", "acme-db")
	r.client("Brightwell School", "school")
	r.client("Coastline Cars")
	r.host("1 hour", true, true, "acme-web", "acme-db")
	r.host("1 hour", true, false, "acme-web", "staff")
	r.host("40 days", false, false, "acme-db")
	r.host("1 hour", false, false, "school")
	r.host("1 hour", true, true, "acme-web", "school")
	r.host("1 hour", false, false)
	r.host("1 hour", true, false, "staff")
	r.exec(`INSERT INTO license_seat_ledger (machine_key, last_seen_at) VALUES ('deleted1', NOW() - INTERVAL '2 days'), ('deleted2', NOW() - INTERVAL '31 days')`)

	c, rows := r.rows()
	want := []clientRow{
		{Label: "Acme Bakery", Hosts: 3, Active30d: 2, Outdated: 2, Security: 1},
		{Label: "Brightwell School", Hosts: 1, Active30d: 1},
		{Label: "Coastline Cars"},
		{Hosts: 3, Active30d: 4, Outdated: 2, Security: 1},
	}
	if !slices.Equal(rows, want) {
		t.Errorf("rows\n%+v, want\n%+v", rows, want)
	}
	if c.hosts != (hostCounts{Total: 7, Active30d: 7, Outdated: 4, Security: 2}) {
		t.Errorf("server %+v", c.hosts)
	}
}

func TestTheThirtyDaysOfAClientAreTheOnesOfTheLicence(t *testing.T) {
	r := newTotalsRig(t)
	r.client("Only", "all")
	r.host("1 hour", false, false, "all")
	r.host("29 days", false, false, "all")
	r.host("31 days", false, false, "all")
	fresh, old, released := r.host("1 hour", false, false, "all"), r.host("40 days", false, false, "all"), r.host("40 days", false, false, "all")
	r.exec(`UPDATE hosts SET status = 'pending' WHERE id = ANY($1)`, []string{fresh, old})
	r.exec(`UPDATE hosts SET read_only_released_at = NOW() WHERE id = $1`, released)
	c, rows := r.rows()
	if len(rows) != 1 || rows[0].Active30d != c.hosts.Active30d || rows[0].Active30d != 4 {
		t.Errorf("client %+v, licence %d", rows, c.hosts.Active30d)
	}
}

func TestHostsThatMoveWhileTheyAreCountedNeverAddUpToMore(t *testing.T) {
	r := newTotalsRig(t)
	r.client("A", "a")
	r.client("B", "b")
	for range 20 {
		r.host("1 hour", true, true, "a")
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := r.d.Exec(context.Background(), `DELETE FROM hosts WHERE id IN (SELECT id FROM hosts LIMIT 10)`); err != nil {
				t.Error(err)
				return
			}
			if _, err := r.d.Exec(context.Background(), `WITH h AS (INSERT INTO hosts (id, machine_id, friendly_name, os_type, os_version, last_update, status, api_id, api_key, created_at, updated_at)
				SELECT n, n, n, 'linux', '1', NOW(), 'active', n, n, NOW(), NOW() FROM unnest($1::text[]) n RETURNING id)
				INSERT INTO host_group_memberships (id, host_id, host_group_id) SELECT id, id, $2::text FROM h`, newIDs(10), []string{"a", "b"}[i%2]); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	for range 150 {
		r.rows()
	}
	close(stop)
	<-stopped
}

func newIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = uuid.NewString()
	}
	return ids
}

func TestClientNamesAreCleanedAndCounted(t *testing.T) {
	r := newTotalsRig(t)
	r.client("Tab\there\u202e", "g1")
	r.client("\u200b\u200b")
	r.client(strings.Repeat("x", 300))
	_, rows := r.rows()
	for _, row := range rows {
		if row.Label == "" || cleanText(row.Label, maxNameRunes) != row.Label {
			t.Errorf("%q would be refused by the home", row.Label)
		}
	}
	if len(rows) != 3 {
		t.Fatalf("%+v", rows)
	}
	c, err := countOwn(context.Background(), r.d, 2)
	if err != nil || !c.tooMany || c.rows != nil {
		t.Errorf("3 clients with room for 2: %+v %v", c, err)
	}
	if c, err = countOwn(context.Background(), r.d, 3); err != nil || c.tooMany || len(c.rows) != 3 {
		t.Errorf("3 clients with room for 3: %+v %v", c, err)
	}
}

func TestRowsThatDoNotFitIntoAReportAreNotSent(t *testing.T) {
	rows := func(n, name int, count int32) ownCounts {
		c := ownCounts{rows: make([]clientRow, n)}
		for i := range c.rows {
			c.rows[i] = clientRow{Label: strings.Repeat("x", name), Hosts: count, Active30d: count, Outdated: count, Security: count}
		}
		return c
	}
	for _, c := range []struct {
		n, name int
		count   int32
		want    bool
	}{{0, 0, 0, true}, {1000, 50, 99, true}, {800, 50, maxCount, true}, {1000, 100, 99, false}} {
		got, ok := rows(c.n, c.name, c.count).rowsToSend()
		if ok != c.want {
			t.Errorf("%d clients with names of %d characters: %v", c.n, c.name, ok)
		}
		if !ok {
			continue
		}
		summary := testSummary()
		b, err := json.Marshal(struct {
			reportRequest
			Rows []clientRow `json:"labels"`
		}{reportRequest{Number: 1 << 60, ID: randomText(reportIDBytes), Address: textOrNil("https://" + strings.Repeat("a", 260)), Summary: summary}, got})
		if err != nil || len(b) > reportBodyLimit {
			t.Errorf("%d clients with names of %d characters: the report is %d bytes, %v", c.n, c.name, len(b), err)
		}
	}
	if _, ok := (ownCounts{tooMany: true}).rowsToSend(); ok {
		t.Error("too many clients, but sent")
	}
}

func TestWithRest(t *testing.T) {
	total := hostCounts{Total: 10, Active30d: 12, Outdated: 3, Security: 1}
	rows := []clientRow{{Label: "A", Hosts: 4, Active30d: 4, Outdated: 3, Security: 1}, {Label: "B", Hosts: 6, Active30d: 6}}
	got, ok := withRest(total, rows)
	if !ok || !slices.Equal(got, append(slices.Clone(rows), clientRow{Active30d: 2})) {
		t.Errorf("%+v %v", got, ok)
	}
	if len(rows) != 2 {
		t.Error("the caller's rows were changed")
	}
	if got, ok := withRest(hostCounts{Total: 10, Active30d: 10, Outdated: 3, Security: 1}, rows); !ok || len(got) != 2 {
		t.Errorf("rows that already add up: %+v %v", got, ok)
	}
	for _, less := range []hostCounts{{Total: 9, Active30d: 12, Outdated: 3, Security: 1}, {Total: 10, Active30d: 9, Outdated: 3, Security: 1}, {Total: 10, Active30d: 12, Outdated: 2, Security: 1}, {Total: 10, Active30d: 12, Outdated: 3}} {
		if _, ok := withRest(less, rows); ok {
			t.Errorf("more clients than the server has: %+v", less)
		}
	}
	big := []clientRow{{Label: "A", Hosts: maxCount}, {Label: "B", Hosts: maxCount}}
	if _, ok := withRest(hostCounts{Total: 1}, slices.Repeat(big, 500)); ok {
		t.Error("the sum ran over")
	}
}

type testServer struct {
	name, owner        string
	hosts              hostCounts
	rows               []clientRow
	unconfirmed, ended bool
}

func (r *totalsRig) servers(servers ...testServer) {
	r.t.Helper()
	for i, s := range servers {
		var labels []byte
		if s.rows != nil {
			full, ok := withRest(s.hosts, s.rows)
			if !ok {
				r.t.Fatal("test rows do not add up")
			}
			labels, _ = json.Marshal(full)
		}
		id := fmt.Sprintf("s%d", i)
		r.exec(`INSERT INTO msp_fleet_clients (id, name, created_at) VALUES ($1, $2, NOW())`, id, s.name)
		r.exec(`INSERT INTO msp_fleet_codes (id, client_id, secret_hash, confirms_itself, created_at, expires_at, used_at) VALUES ($1, $1, $1, false, NOW(), NOW(), NOW())`, id)
		r.exec(`INSERT INTO msp_fleet_members (id, client_id, code_id, token_hash, install_id, joined_at, confirmed_at, ended_at, ended_reason, last_report_at, last_ip, product_version, licence_state, licence_owner,
			hosts_total, hosts_active_30d, hosts_outdated, hosts_security, security_updates, labels)
			VALUES ($1, $1, $1, $1, $1, NOW(), $2, $3, $4, '2026-12-26T05:00:00', '1', '2.2.0', 'active', $5, $6, $7, $8, $9, 99, $10)`,
			id, onlyIf(!s.unconfirmed), onlyIf(s.ended), textOrNil(map[bool]string{true: reasonLeft}[s.ended]), s.owner, s.hosts.Total, s.hosts.Active30d, s.hosts.Outdated, s.hosts.Security, labels)
	}
}

func onlyIf(ok bool) *time.Time {
	if !ok {
		return nil
	}
	now := time.Now().UTC()
	return &now
}

func shownNames(p tablePage) []string {
	var out []string
	for _, r := range p.Rows {
		out = append(out, deref(r.Name)+"@"+r.Server+"/"+strconv.Itoa(int(*r.Hosts)))
	}
	return out
}

func mixedFleet(t *testing.T) (*totalsRig, ownServer) {
	t.Helper()
	r := newTotalsRig(t)
	r.servers(
		testServer{name: "Shared clients", owner: ownerProvided, hosts: hostCounts{Total: 170, Active30d: 180, Outdated: 9, Security: 3}, rows: []clientRow{{Label: "Acme Bakery", Hosts: 74, Active30d: 80, Outdated: 5, Security: 3}, {Label: "Brightwell School", Hosts: 88, Active30d: 88, Outdated: 4}}},
		testServer{name: "Harbour Dental", owner: ownerProvided, hosts: hostCounts{Total: 22, Active30d: 23, Outdated: 3, Security: 1}},
		testServer{name: "Northgate Law", owner: ownerOwn, hosts: hostCounts{Total: 64, Active30d: 64}},
		testServer{name: "Nobody confirmed", owner: ownerOwn, hosts: hostCounts{Total: 5}, unconfirmed: true},
		testServer{name: "Gone", owner: ownerOwn, hosts: hostCounts{Total: 6}, ended: true},
	)
	return r, ownServer{name: "home.example", summary: summary{Licence: licenceInfo{Owner: ownerOwn}}, rows: []clientRow{{Label: "Coastline Cars", Hosts: 20, Active30d: 20}, {Hosts: 4, Active30d: 4}}}
}

func TestTableOfAllClients(t *testing.T) {
	r, own := mixedFleet(t)
	load := func(search string, start, size int32) tablePage {
		t.Helper()
		p, err := loadTable(context.Background(), r.d, own, search, start, size)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	all := load("", 0, 100)
	want := []string{"Brightwell School@Shared clients/88", "Acme Bakery@Shared clients/74", "Northgate Law@Northgate Law/64", "Harbour Dental@Harbour Dental/22", "Coastline Cars@home.example/20", "@Shared clients/8", "@home.example/4"}
	if got := shownNames(all); !slices.Equal(got, want) || all.Total != 7 {
		t.Errorf("%d rows\n%q, want\n%q", all.Total, got, want)
	}
	if r := all.Rows[4]; r.ServerID != nil || r.Licence != ownerOwn {
		t.Errorf("the home's own row: %+v", r)
	}
	if r := all.Rows[1]; deref(r.ServerID) != "s0" || r.Licence != ownerProvided || *r.Active30d != 80 || *r.Outdated != 5 || *r.Security != 3 {
		t.Errorf("a client's row: %+v", r)
	}
	if p := load("", 2, 2); !slices.Equal(shownNames(p), want[2:4]) || p.Total != 7 {
		t.Errorf("second page: %d %q", p.Total, shownNames(p))
	}
	if p := load("", 50, 10); len(p.Rows) != 0 || p.Total != 7 {
		t.Errorf("past the end: %+v", p)
	}
	for search, want := range map[string][]string{"bAkEr": {want[1]}, "shared": {want[0], want[1], want[5]}, "home.ex": {want[4], want[6]}, "%": nil, "_": nil, "nobody": nil, "gone": nil} {
		if p := load(search, 0, 100); !slices.Equal(shownNames(p), want) || int(p.Total) != len(want) {
			t.Errorf("%q: %d %q", search, p.Total, shownNames(p))
		}
	}
	if raw, _ := json.Marshal(load("nobody", 0, 1)); string(raw) != `{"rows":[],"total":0}` {
		t.Errorf("an empty page: %s", raw)
	}
}

func TestCSV(t *testing.T) {
	r, own := mixedFleet(t)
	r.exec(`UPDATE msp_fleet_clients SET name = '=1+HYPERLINK("http://evil","x")' WHERE id = 's2'`)
	billed := func(m db.ListFleetServersForCSVRow) (int32, bool) { return 21, m.MembershipID == "s1" }
	raw, err := writeCSV(context.Background(), r.d, own, billed, time.Date(2026, 12, 26, 6, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte("\xef\xbb\xbfclient,server,licence,hosts,hosts_30_days,outdated,security_updates,last_report\r\n")) {
		t.Errorf("start of the file: %q", raw[:80])
	}
	lines, err := csv.NewReader(bytes.NewReader(raw[3:])).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	const report = "2026-12-26T05:00:00Z"
	formula := `'=1+HYPERLINK("http://evil","x")`
	want := [][]string{
		{"Coastline Cars", "home.example", "own", "20", "20", "0", "0", "2026-12-26T06:00:00Z"},
		{"Not assigned to a client", "home.example", "own", "4", "4", "0", "0", "2026-12-26T06:00:00Z"},
		{formula, formula, "own", "64", "64", "0", "0", report},
		{"Harbour Dental", "Harbour Dental", "provided", "22", "21", "3", "1", report},
		{"Acme Bakery", "Shared clients", "provided", "74", "80", "5", "3", report},
		{"Brightwell School", "Shared clients", "provided", "88", "88", "4", "0", report},
		{"Not assigned to a client", "Shared clients", "provided", "8", "12", "0", "0", report},
	}
	if !reflect.DeepEqual(lines[1:], want) {
		t.Errorf("lines\n%q, want\n%q", lines[1:], want)
	}
	sum := 0
	for _, l := range lines[1:] {
		n, _ := strconv.Atoi(l[3])
		sum += n
	}
	if sum != 170+22+64+24 {
		t.Errorf("the hosts column adds up to %d", sum)
	}
	unknown := func(db.ListFleetServersForCSVRow) (int32, bool) { return 0, false }
	if raw, err = writeCSV(context.Background(), r.d, own, unknown, time.Now()); err != nil || !strings.Contains(string(raw), "Harbour Dental,Harbour Dental,provided,22,23,3,1,") {
		t.Errorf("without a billed figure the server's own count is used: %v\n%s", err, raw)
	}
}

func TestPlainCell(t *testing.T) {
	for in, want := range map[string]string{"=1": "'=1", "+1": "'+1", "-1": "'-1", "@a": "'@a", "\ta": "'\ta", "\ra": "'\ra", "Acme": "Acme", "A=1": "A=1", "": "", "Ärzte": "Ärzte",
		"x;=1+1;": "x;'=1+1;", "x; @a": "x; '@a", "x;\"=1": "x;\"'=1", "=1;-2": "'=1;'-2", "x;y=1": "x;y=1"} {
		if got := plainCell(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func (n *node) totalsRig() *totalsRig { return &totalsRig{t: n.t, d: n.d} }

func names(v any) []string {
	var out []string
	rows, _ := v.([]any)
	for _, r := range rows {
		m, _ := r.(map[string]any)
		name, _ := m["name"].(string)
		out = append(out, fmt.Sprintf("%s/%v/%v/%v/%v", name, m["hosts"], m["active_30d"], m["outdated"], m["security"]))
	}
	return out
}

func (n *node) share(on bool) reply {
	n.t.Helper()
	return n.api("PUT", "/fleet-membership/client-totals", map[string]bool{"enabled": on})
}

func TestAMemberSharesItsClientsOnlyWhenItsAdminSaysSo(t *testing.T) {
	home, client, id := joined(t)
	r := client.totalsRig()
	r.client("Acme Bakery", "acme")
	r.client("Brightwell School", "school")
	r.host("1 hour", true, true, "acme")
	r.host("1 hour", false, false, "school")
	r.host("1 hour", false, false)
	r.exec(`INSERT INTO license_seat_ledger (machine_key, last_seen_at) VALUES ('gone', NOW())`)
	var sent strings.Builder
	home.recordBodies(&sent)

	client.report()
	v := client.must(200, "GET", "/fleet-membership", nil)
	if v.get("client_totals.enabled") != false || v.get("client_totals.clients") != 2.0 || v.get("client_totals.problem") != nil || strings.Contains(string(v.body), `"client_totals"]`) {
		t.Errorf("before: %s", v.body)
	}
	if strings.Contains(sent.String(), "Acme") || strings.Contains(sent.String(), "labels") {
		t.Fatalf("client names left the server without consent: %s", sent.String())
	}
	if v := home.wantStatus(id, statusOK); v.get("client.member.client_count") != nil || strings.Contains(string(v.body), `"clients"`) {
		t.Errorf("the home shows clients nobody shared: %s", v.body)
	}

	if out := client.share(true); out.status != 200 || out.get("client_totals.enabled") != true || !strings.Contains(string(out.body), `"client_totals"]`) {
		t.Fatalf("switch on: %d %s", out.status, out.body)
	}
	client.send("", "")
	v = home.wantStatus(id, statusOK)
	want := []string{"Acme Bakery/1/1/1/1", "Brightwell School/1/1/0/0", "/1/2/0/0"}
	if got := names(v.get("client.member.clients")); !slices.Equal(got, want) || v.get("client.member.client_count") != 2.0 {
		t.Errorf("rows %q, want %q: %s", got, want, v.body)
	}
	if v.get("client.member.summary.hosts.total") != 3.0 || v.get("client.member.summary.hosts.active_30d") != 4.0 {
		t.Errorf("the server's own total: %s", v.body)
	}
	list := home.must(200, "GET", "/fleet/clients", nil)
	if strings.Contains(string(list.body), "Acme") || !strings.Contains(string(list.body), `"client_count":2`) {
		t.Errorf("the list carries a count and no rows: %s", list.body)
	}

	if out := client.share(true); out.status != 200 || client.audits(auditFleetShares) != 1 {
		t.Errorf("switching on twice: %d, %d audit entries", out.status, client.audits(auditFleetShares))
	}
	client.share(false)
	client.send("", "")
	if n := home.count(`SELECT COUNT(*) FROM msp_fleet_members WHERE labels IS NOT NULL`); n != 0 {
		t.Error("the home keeps the names after the switch was turned off")
	}
	if v := home.wantStatus(id, statusOK); v.get("client.member.client_count") != nil {
		t.Errorf("%s", v.body)
	}
	if n := client.count(`SELECT COUNT(*) FROM audit_logs WHERE event = $1 AND user_id IS NOT NULL AND details::jsonb->>'enabled' = 'false'`, auditFleetShares); n != 1 {
		t.Errorf("%d audit entries for switching off", n)
	}
}

func TestSharedNamesGoWhenTheMembershipEnds(t *testing.T) {
	for how, end := range map[string]func(home, client *node, id string){
		"left": func(_, client *node, _ string) {
			client.must(200, "POST", "/fleet-membership/leave", nil)
			client.report()
		},
		"removed": func(home, _ *node, id string) { home.must(200, "DELETE", "/fleet/clients/"+id, nil) },
		"not ours": func(home, _ *node, id string) {
			home.must(200, "POST", "/fleet/clients/"+id+"/not-ours", map[string]string{"membership_id": home.membershipID(id)})
		},
	} {
		home, client, id := joined(t)
		client.totalsRig().client("Acme Bakery")
		client.share(true)
		client.send("", "")
		if n := home.count(`SELECT COUNT(*) FROM msp_fleet_members WHERE labels::text LIKE '%Acme%'`); n != 1 {
			t.Fatalf("%s: nothing shared", how)
		}
		end(home, client, id)
		if n := home.count(`SELECT COUNT(*) FROM msp_fleet_members WHERE labels IS NOT NULL`); n != 0 {
			t.Errorf("%s: the names stay", how)
		}
	}
}

func TestSharingStartsOffForEveryMembership(t *testing.T) {
	home, client, id := joined(t)
	client.share(true)
	client.must(200, "POST", "/fleet-membership/leave", nil)
	client.report()
	if out := client.share(true); out.status != 409 || out.code() != "not_joined" {
		t.Errorf("without a fleet: %d %s", out.status, out.body)
	}
	client.mustJoin(home.must(201, "POST", "/fleet/clients/"+id+"/code", map[string]bool{"confirms_itself": false}).json["code"].(string))
	if v := client.must(200, "GET", "/fleet-membership", nil); v.get("client_totals.enabled") != false {
		t.Errorf("%s", v.body)
	}
	for _, body := range []any{map[string]any{}, map[string]any{"enabled": nil}, map[string]any{"enabled": "yes"}, map[string]any{"enabled": true, "x": 1}} {
		if out := client.api("PUT", "/fleet-membership/client-totals", body); out.code() != "invalid_request" {
			t.Errorf("%v: %d %s", body, out.status, out.body)
		}
	}
	client.exec(`INSERT INTO role_permissions (id, role, can_manage_license, updated_at) VALUES ('nl', 'nl', false, NOW())`)
	if out := client.request("PUT", "/fleet-membership/client-totals", client.signIn("nl", nil), map[string]bool{"enabled": true}, nil); out.status != 403 {
		t.Errorf("without can_manage_license: %d", out.status)
	}
	if out := client.request("PUT", "/fleet-membership/client-totals", client.token, map[string]bool{"enabled": true}, map[string]string{"Origin": "https://evil.example"}); out.status != 403 {
		t.Errorf("from another site: %d", out.status)
	}
}

func TestTooManyClientsAreNotSentAndThePageSaysSo(t *testing.T) {
	home, client, id := joined(t)
	client.exec(`INSERT INTO msp_clients (id, name) SELECT 'c'||i, 'Client '||i FROM generate_series(1,1001) i`)
	out := client.share(true)
	if out.get("client_totals.problem") != "too_many_clients" || out.get("client_totals.clients") != 1001.0 {
		t.Errorf("%s", out.body)
	}
	client.send("", "")
	if v := home.wantStatus(id, statusOK); v.get("client.member.client_count") != nil {
		t.Errorf("%s", v.body)
	}
	if row := client.current(); row.LastError != nil || row.ReportNumber != 1 {
		t.Errorf("the rest of the report: %+v", row)
	}
	client.exec(`DELETE FROM msp_clients WHERE id = 'c1'`)
	client.exec(`UPDATE msp_clients SET name = RPAD(name || ' ', 100, 'x')`)
	client.report()
	if row := client.current(); row.LastError != nil || row.ReportNumber != 2 {
		t.Errorf("rows that do not fit stopped the report: %+v", row)
	}
	if v := client.must(200, "GET", "/fleet-membership", nil); v.get("client_totals.problem") != "too_many_clients" {
		t.Errorf("rows that do not fit: %s", v.body)
	}
	if v := home.wantStatus(id, statusOK); v.get("client.member.client_count") != nil {
		t.Errorf("rows that do not fit: %v", v.get("client.member.client_count"))
	}
	client.exec(`UPDATE msp_clients SET name = 'Client ' || id`)
	client.report()
	if v := home.wantStatus(id, statusOK); v.get("client.member.client_count") != 1000.0 {
		t.Errorf("a thousand clients: %v", v.get("client.member.client_count"))
	}
	if v := client.must(200, "GET", "/fleet-membership", nil); v.get("client_totals.problem") != nil {
		t.Errorf("%s", v.body)
	}
}

func TestHomeRefusesRowsAboveTheTotal(t *testing.T) {
	home := newNode(t, "home", "core", "msp")
	id, code := home.addClient("Harbour Dental", true)
	token := randomText(secretBytes)
	join := rawJoin(code)
	join.TokenHash = hashToken(token)
	if out := home.public(joinPath, "", join); out.status != 200 {
		t.Fatalf("%d %s", out.status, out.body)
	}
	send := func(number int64, rows []clientRow) reply {
		s := testSummary()
		s.Labels = rows
		return home.public(reportPath, token, reportRequest{Number: number, ID: randomText(reportIDBytes), Summary: s})
	}
	for name, rows := range map[string][]clientRow{
		"hosts": {{Label: "A", Hosts: 3}, {Label: "B", Hosts: 3}}, "30 days": {{Label: "A", Active30d: 6}}, "outdated": {{Label: "A", Outdated: 3}}, "security": {{Label: "A", Security: 2}},
		"negative": {{Label: "A", Active30d: -1}}, "no name": {{Hosts: 1}},
	} {
		if out := send(1, rows); out.status != 403 {
			t.Errorf("%s: %d %s", name, out.status, out.body)
		}
	}
	if out := send(1, []clientRow{{Label: "A", Hosts: 5, Active30d: 5, Outdated: 2, Security: 1}}); out.status != 200 {
		t.Fatalf("rows that match: %d %s", out.status, out.body)
	}
	if v := home.wantStatus(id, statusOK); !slices.Equal(names(v.get("client.member.clients")), []string{"A/5/5/2/1"}) || v.get("client.member.client_count") != 1.0 {
		t.Errorf("%s", v.body)
	}
	if out := send(2, []clientRow{}); out.status != 200 {
		t.Fatalf("%d %s", out.status, out.body)
	}
	if v := home.wantStatus(id, statusOK); !slices.Equal(names(v.get("client.member.clients")), []string{"/5/5/2/1"}) || v.get("client.member.client_count") != 0.0 {
		t.Errorf("shared, but without clients: %s", v.body)
	}
	home.exec(`UPDATE msp_fleet_members SET confirmed_at = NULL`)
	if v := home.wantStatus(id, statusConfirm); v.get("client.member.client_count") != nil || strings.Contains(string(v.body), `"clients"`) {
		t.Errorf("a member nobody confirmed: %s", v.body)
	}
}

func TestTotalsRoutes(t *testing.T) {
	home, client, _ := joined(t)
	home.totalsRig().client("Coastline Cars", "coast")
	home.totalsRig().host("1 hour", true, false, "coast")
	home.totalsRig().host("1 hour", false, false)
	client.totalsRig().client("Acme Bakery", "acme")
	client.totalsRig().host("1 hour", false, false, "acme")
	client.share(true)
	client.send("", "")

	list := home.must(200, "GET", "/fleet/clients", nil)
	if got := names(list.get("own.clients")); !slices.Equal(got, []string{"Coastline Cars/1/1/1/0", "/1/1/0/0"}) || list.get("own.summary.hosts.total") != 2.0 || list.get("own.summary.licence.owner") != "own" {
		t.Errorf("own: %q %v", got, list.get("own.summary"))
	}
	table := home.must(200, "GET", "/fleet/client-totals?search=a&limit=10", nil)
	var page tablePage
	if err := json.Unmarshal(table.body, &page); err != nil || page.Total != 3 {
		t.Errorf("%v %s", err, table.body)
	}
	for query, want := range map[string]int{"?limit=500&offset=0": 200, "?limit=501": 400, "?limit=0": 400, "?offset=-1": 400, "?limit=x": 400, "?offset=99999999999": 400, "?search=" + strings.Repeat("a", 5000): 200, "?search=%00%ff": 200} {
		home.must(want, "GET", "/fleet/client-totals"+query, nil)
	}
	file := home.must(200, "GET", "/fleet/clients.csv", nil)
	if h := file.header; h.Get("Cache-Control") != "no-store" || h.Get("Content-Type") != "text/csv; charset=utf-8" || h.Get("Content-Disposition") != `attachment; filename="patchmon-fleet-`+testUnit.now().Format(time.DateOnly)+`.csv"` {
		t.Errorf("%v", h)
	}
	if !strings.Contains(string(file.body), "\r\nAcme Bakery,Harbour Dental,none,1,1,0,0,") || strings.Count(string(file.body), "\r\n") != 4 {
		t.Errorf("%s", file.body)
	}
	home.exec(`INSERT INTO role_permissions (id, role, can_view_fleet, updated_at) VALUES ('v', 'v', true, NOW()), ('x', 'x', false, NOW())`)
	viewer, nobody, bare := home.signIn("v", nil), home.signIn("x", nil), newNode(t, "bare")
	for _, path := range []string{"/fleet/clients.csv", "/fleet/client-totals", "/fleet/clients"} {
		for token, want := range map[string]int{viewer: 200, nobody: 403, "": 401} {
			if out := home.request("GET", path, token, nil, nil); out.status != want {
				t.Errorf("%s: %d, want %d", path, out.status, want)
			}
		}
		if out := bare.api("GET", path, nil); out.status != 402 {
			t.Errorf("%s without the module: %d", path, out.status)
		}
	}
}

func TestCSVUsesTheBilledFigure(t *testing.T) {
	home, client, _ := joined(t)
	client.totalsRig().host("1 hour", false, false)
	client.report()
	home.exec(`UPDATE msp_fleet_members SET licence_owner = 'provided'`)
	home.exec(`INSERT INTO msp_fleet_licences (membership_id, client_id, install_id, secret_hash, state, hosts, created_at) SELECT id, client_id, install_id, 'x', 'issued', 7, NOW() FROM msp_fleet_members`)
	if file := home.must(200, "GET", "/fleet/clients.csv", nil); !strings.Contains(string(file.body), "Harbour Dental,Harbour Dental,provided,1,7,0,0,") {
		t.Errorf("%s", file.body)
	}
	home.exec(`UPDATE msp_fleet_members SET licence_owner = 'own'`)
	if file := home.must(200, "GET", "/fleet/clients.csv", nil); !strings.Contains(string(file.body), "Harbour Dental,Harbour Dental,own,1,1,0,0,") {
		t.Errorf("a client's own licence: %s", file.body)
	}
}

func TestOwnWorkspacesInTheTableAndTheCSV(t *testing.T) {
	home, client := newWorkspacesNode(t, "home", "core", "msp"), newWorkspacesNode(t, "client")
	id, code := home.addClient("Harbour Dental", false)
	client.mustJoin(code)
	home.confirm(id)
	client.totalsRig().host("1 hour", false, false)
	client.report()
	home.totalsRig().client("Coastline Cars", "coast")
	home.totalsRig().host("1 hour", true, false, "coast")
	home.totalsRig().host("1 hour", false, false)
	formula := `=HYPERLINK("http://evil","x")`
	for i, w := range []struct {
		name, state string
		hosts       int
	}{{"Active Ltd", "active", 12}, {formula, "suspended", 7}, {"Never counted", "active", -1}, {"Deleted", "deleted", 90}, {"Released", "released", 91}, {"Half made", "creating", -1}} {
		var usage []byte
		if w.hosts >= 0 {
			usage, _ = json.Marshal(license.Usage{TotalHosts: w.hosts, ActiveHosts30d: w.hosts - 1, Outdated: 2, Security: 1})
		}
		home.exec(`INSERT INTO msp_workspaces (id, name, address, state, database_name, password_enc, admin_username, admin_email, admin_first_name, admin_last_name, active_at, usage, counted_at)
			VALUES ($1::text, $2, 'w' || $1::text || '.example.test', $3, 'patchmon_ws_000000000000000' || $1::text, 'x', 'a', 'a', 'a', 'a', NOW(), $4::jsonb, CASE WHEN $4::jsonb IS NOT NULL THEN TIMESTAMPTZ '2026-12-27T01:00:00Z' END)`,
			strconv.Itoa(i), w.name, w.state, usage)
	}

	list := home.must(200, "GET", "/fleet/clients", nil)
	onThePage := list.get("totals.hosts").(float64) + list.get("own.summary.hosts.total").(float64) + 12 + 7
	raw := home.must(200, "GET", "/fleet/clients.csv", nil).body
	lines, err := csv.NewReader(bytes.NewReader(raw[3:])).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	sum, seen := 0, map[string][]string{}
	for _, l := range lines[1:] {
		if seen[l[0]] != nil {
			t.Errorf("twice: %q", l)
		}
		seen[l[0]] = l
		n, _ := strconv.Atoi(l[3])
		sum += n
	}
	if float64(sum) != onThePage || len(lines) != 1+6 {
		t.Errorf("the file adds up to %d, the page to %v: %q", sum, onThePage, lines)
	}
	for name, want := range map[string][]string{
		"Active Ltd":    {"Active Ltd", "w0.example.test", "own", "12", "11", "2", "1", "2026-12-27T01:00:00Z"},
		"'" + formula:   {"'" + formula, "w1.example.test", "own", "7", "6", "2", "1", "2026-12-27T01:00:00Z"},
		"Never counted": {"Never counted", "w2.example.test", "own", "", "", "", "", ""},
	} {
		if !slices.Equal(seen[name], want) {
			t.Errorf("%q, want %q", seen[name], want)
		}
	}

	var page tablePage
	if err := json.Unmarshal(home.must(200, "GET", "/fleet/client-totals", nil).body, &page); err != nil || page.Total != 6 {
		t.Fatalf("%v %+v", err, page)
	}
	sum = 0
	for _, r := range page.Rows {
		if r.Workspace != (r.ServerID == nil && strings.HasPrefix(r.Server, "w")) {
			t.Errorf("%+v", r)
		}
		if r.Hosts != nil {
			sum += int(*r.Hosts)
		}
	}
	if last := page.Rows[5]; float64(sum) != onThePage || !last.Workspace || last.Hosts != nil || last.Active30d != nil || *last.Name != "Never counted" || *page.Rows[2].Name != formula {
		t.Errorf("the table adds up to %d, the page to %v: %+v", sum, onThePage, last)
	}
	if err := json.Unmarshal(home.must(200, "GET", "/fleet/client-totals?search=w1.example", nil).body, &page); err != nil || page.Total != 1 {
		t.Errorf("search by address: %v %+v", err, page)
	}
}
