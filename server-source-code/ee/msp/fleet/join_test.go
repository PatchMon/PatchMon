package fleet

import (
	"strings"
	"testing"
)

func TestJoinConfirmReport(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	client.addHosts(3, 1)
	id, code := home.addClient("Harbour Dental", false)
	home.wantStatus(id, statusWaiting)

	look := client.must(200, "POST", "/fleet-membership/lookup", map[string]string{"code": code})
	if look.get("home.host") != home.host || look.get("home.name") != "Example MSP" || look.get("home.name_verified") != false || look.json["confirms_itself"] != false {
		t.Fatalf("lookup: %s", look.body)
	}
	home.wantStatus(id, statusWaiting)

	client.mustJoin(code)
	v := home.wantStatus(id, statusConfirm)
	if v.get("client.member.address") != nil || v.get("client.member.new_address") != "https://"+client.host || v.get("client.member.summary.hosts.total") != 3.0 || v.get("client.member.confirmed_at") != nil {
		t.Fatalf("before confirming: %s", v.body)
	}
	home.confirm(id)
	v = home.wantStatus(id, statusOK)
	if v.get("client.member.address") != "https://"+client.host || v.get("client.member.new_address") != nil {
		t.Fatalf("after confirming: %s", v.body)
	}

	client.addHosts(2, 2)
	client.report()
	v = home.wantStatus(id, statusOK)
	for path, want := range map[string]any{"hosts.total": 5.0, "hosts.active_30d": 5.0, "hosts.outdated": 5.0, "hosts.security": 3.0, "security_updates": 3.0, "licence.state": "unlicensed", "licence.owner": "none"} {
		if got := v.get("client.member.summary." + path); got != want {
			t.Errorf("%s = %v, want %v", path, got, want)
		}
	}
	if row := client.current(); row.ReportNumber != 1 || row.ReportID != nil || row.Failures != 0 {
		t.Fatalf("after one report: %+v", row)
	}
	list := home.must(200, "GET", "/fleet/clients", nil)
	if list.get("totals.members") != 1.0 || list.get("totals.hosts") != 5.0 || list.get("home.usable") != true {
		t.Fatalf("list: %s", list.body)
	}
	for event, want := range map[string]int{auditClientCreated: 1, auditCodeCreated: 1, auditMemberJoined: 1, auditMemberConfirmed: 1} {
		if got := home.audits(event); got != want {
			t.Errorf("home audit %s: %d, want %d", event, got, want)
		}
	}
	if got := client.audits(auditFleetJoined); got != 1 {
		t.Errorf("member audit: %d", got)
	}
}

func TestSecretsAreNeverStoredOrLoggedInTheClear(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	id, text := home.addClient("Harbour Dental", false)
	client.mustJoin(text)
	client.report()
	client.goDown()
	home.goDown()
	client.report()
	code, _ := parseJoinCode(text)
	token := client.secretOf()

	for _, n := range []*node{home, client} {
		rows, err := n.d.Raw(t.Context(), `SELECT table_name FROM information_schema.tables WHERE table_name LIKE 'msp_fleet_%' OR table_name = 'audit_logs'`)
		if err != nil {
			t.Fatal(err)
		}
		var tables []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			tables = append(tables, name)
		}
		rows.Close()
		if len(tables) != 5 {
			t.Fatalf("tables %v", tables)
		}
		for _, table := range tables {
			var dump string
			n.scan(`SELECT COALESCE(string_agg(t::text, ' '), '') FROM `+table+` t`, nil, &dump)
			for name, secret := range map[string]string{"code": text, "code secret": code.secret, "token": token} {
				if strings.Contains(dump, secret) {
					t.Errorf("%s holds the %s in the clear", table, name)
				}
			}
		}
	}
	for name, secret := range map[string]string{"code": text, "code secret": code.secret, "token": token, "code hash": code.hash(), "token hash": hashToken(token)} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("the log holds the %s", name)
		}
	}
	if strings.Contains(string(home.clientView(id).body), hashToken(token)) {
		t.Error("the home UI shows the token hash")
	}
	if home.count(`SELECT COUNT(*) FROM msp_fleet_members WHERE token_hash = $1`, hashToken(token)) != 1 {
		t.Error("the home does not hold the token's hash")
	}
}

func TestReportsCarryNoNames(t *testing.T) {
	home, client := newNode(t, "home", "core", "msp"), newNode(t, "client")
	client.addHosts(2, 1)
	_, code := home.addClient("Harbour Dental", false)
	var bodies strings.Builder
	home.recordBodies(&bodies)
	client.mustJoin(code)
	client.report()
	if !strings.Contains(bodies.String(), `"outdated":2`) {
		t.Fatalf("nothing recorded: %s", bodies.String())
	}
	if strings.Contains(bodies.String(), "secret-host-name") || strings.Contains(bodies.String(), "@example.com") {
		t.Fatalf("a report names a host or a user: %s", bodies.String())
	}
}
