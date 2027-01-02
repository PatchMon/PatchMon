package notifications

import (
	"os"
	"regexp"
	"testing"
)

func TestLabelsAreTheOnesTheAppShows(t *testing.T) {
	src, err := os.ReadFile("../../../frontend/src/utils/alertLabels.js")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`value:\s*"([a-z_]+)",\s*label:\s*"([^"]+)"`).FindAllStringSubmatch(string(src), -1)
	if len(found) != len(eventLabels) || len(found) < 40 {
		t.Errorf("%d labels in the app, %d here", len(found), len(eventLabels))
	}
	for _, m := range found {
		if eventLabels[m[1]] != m[2] {
			t.Errorf("%s: %q here, %q in the app", m[1], eventLabels[m[1]], m[2])
		}
	}
}

func TestHeldBackTexts(t *testing.T) {
	const first = "PatchMon sends at most 60 messages a minute to one destination, so it held back "
	for _, c := range []struct {
		name                string
		fields              []string
		title, log, message string
		severity            string
	}{
		{
			"one powerful credential", []string{"#id", "x", "aa", "2 api_credential_created pr"},
			"1 alert was held back, including 1 new API credential, which can start patching or reboot hosts",
			"1 alert held back by the limit of 60 messages a minute, including 1 new API credential, which can start patching or reboot hosts: API credential created (1).",
			first + "1 alert for this one.\nHeld back: API credential created (1).\n" +
				"Includes 1 new API credential, which can start patching or reboot hosts: check that you expected it.",
			"warning",
		},
		{
			"everything", []string{
				"#id", "x", "#least", "1", "+4 host_down d", "3", "+2 api_credential_created r", "2", "bb", "2 mcp_client_added ",
				"cc", "2 api_credential_created ", "dd", "3 patch_run_failed e", "ee", "1 <b>made up</b> ",
			},
			"At least 9 alerts were held back, including 3 new API credentials, 2 of which can start patching or reboot hosts, and 1 new MCP client",
			"At least 8 alerts held back by the limit of 60 messages a minute, including 3 new API credentials, 2 of which can start patching or reboot hosts, and 1 new MCP client: " +
				"API credential created (3), MCP client added (1), Other events (1); before their delay had passed: Host agent down (3).",
			first + "at least 9 alerts for this one.\nHeld back: API credential created (3), MCP client added (1), Other events (1), Patch run failed (1).\n" +
				"Includes 3 new API credentials, 2 of which can start patching or reboot hosts, and 1 new MCP client: check that you expected each of them.\n" +
				"Also held back before their delay had passed: Host agent down (3). They may have resolved since.\n" +
				"From an earlier summary that could not be delivered: 1.\n" +
				"If PatchMon raises one of the other alerts again, that alert is sent or counted again.",
			"critical",
		},
		{
			"all from earlier", []string{"#id", "x", "aa", "1 user_login e", "bb", "1 user_login e"},
			"2 alerts were held back", "",
			first + "2 alerts for this one.\nHeld back: User login (2).\nFrom an earlier summary that could not be delivered: 2.\n" +
				"If PatchMon raises one of these alerts again, that alert is sent or counted again.",
			"warning",
		},
	} {
		b := parseHeld(c.fields)
		s := b.Summary(HeldBackPayload{DestinationID: "d"}, "https://pm.example/")
		if b.ID != "x" || s.Title != c.title || b.LogText() != c.log || s.Message != c.message || s.Severity != c.severity {
			t.Errorf("%s:\n%s\n%s\n%s\n%s", c.name, s.Title, b.LogText(), s.Message, s.Severity)
		}
		if s.Metadata["app_link"] != "https://pm.example/reporting?tab=log" {
			t.Errorf("link %v", s.Metadata["app_link"])
		}
	}
}

func TestHeldBackTextsStayShort(t *testing.T) {
	fields := []string{"+2 api_credential_created pr", "1000000", "#least", "1"}
	for typ := range eventLabels {
		fields = append(fields, "+1 "+typ+" ", "1000000", "+1 "+typ+" d", "1000000")
	}
	b := parseHeld(fields)
	if s := *StoredDeliveryError(new(b.LogText())); s != b.LogText() {
		t.Errorf("%d characters: %s", len(s), s)
	}
}

func TestPowerComesFromTheFlagsOnly(t *testing.T) {
	ev := Event{Type: "api_credential_created", Severity: "warning", Title: "API credential that can start patching created - can_reboot_hosts", Metadata: map[string]interface{}{"can_start_patching": false, "can_reboot_hosts": "true"}}
	if v := heldValue(ev, true); v != "2 api_credential_created " {
		t.Errorf("%q", v)
	}
	ev.Metadata["can_reboot_hosts"] = true
	if v := heldValue(ev, false); v != "2 api_credential_created r" {
		t.Errorf("%q", v)
	}
	if a, b := heldValue(Event{Type: "host_down"}, true), heldValue(Event{Type: "host_down"}, false); a != "1 host_down d" || b != "1 host_down " {
		t.Errorf("%q, %q", a, b)
	}
}

func TestMultiContextKeepsTheHost(t *testing.T) {
	defer func(prev func() bool) { multiContextEnabled = prev }(multiContextEnabled)
	for multi, want := range map[bool]string{true: "pm.example", false: ""} {
		multiContextEnabled = func() bool { return multi }
		if p := heldFor(t.Context(), "pm.example", "internal-alerts"); p.Host != want {
			t.Errorf("multi %v: %q", multi, p.Host)
		}
	}
}
