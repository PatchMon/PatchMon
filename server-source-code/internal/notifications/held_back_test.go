package notifications

import (
	"os"
	"regexp"
	"strconv"
	"strings"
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
	for _, c := range []struct {
		name                string
		fields              []string
		title, log, message string
		severity            string
	}{
		{
			"one credential", []string{"#id", "x", "#owner", "7", "aa", "2 api_credential_created"},
			"1 alert was held back, including a new API credential",
			"1 alert held back by the limit of 60 messages a minute: API credential created (1).",
			"PatchMon sends at most 60 messages a minute to one destination, so it held back 1 alert for this one.\n" +
				"Held back: API credential created (1).\n" +
				"Includes 1 new API credential: check that you expected it.\n" +
				"If PatchMon raises this alert again, it arrives as a message of its own.",
			"warning",
		},
		{
			"mixed, with counters", []string{"#id", "x", "+4 host_down", "9", "aa", "4 host_down", "bb", "2 mcp_client_added", "cc", "2 api_credential_created", "dd", "2 api_credential_created", "ee", "1 <b>made up</b>"},
			"14 alerts were held back, including new API credentials and a new MCP client",
			"14 alerts held back by the limit of 60 messages a minute: API credential created (2), MCP client added (1), Host agent down (10), Other events (1).",
			"PatchMon sends at most 60 messages a minute to one destination, so it held back 14 alerts for this one.\n" +
				"Held back: API credential created (2), MCP client added (1), Host agent down (10), Other events (1).\n" +
				"Includes 2 new API credentials and 1 new MCP client: check that you expected each of them.\n" +
				"If PatchMon raises one of these alerts again, it arrives as a message of its own.",
			"critical",
		},
		{
			"nothing that gives access", []string{"#id", "x", "aa", "1 user_login", "bb", "1 user_login"},
			"2 alerts were held back",
			"2 alerts held back by the limit of 60 messages a minute: User login (2).",
			"PatchMon sends at most 60 messages a minute to one destination, so it held back 2 alerts for this one.\n" +
				"Held back: User login (2).\n" +
				"If PatchMon raises one of these alerts again, it arrives as a message of its own.",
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
	var fields []string
	for typ := range eventLabels {
		fields = append(fields, "+1 "+typ, "1000000")
	}
	b := parseHeld(fields)
	if s := b.LogText(); len(s) > 500 || !strings.Contains(s, "other kinds (") || !strings.Contains(s, "API credential created (1000000)") {
		t.Errorf("%d characters: %s", len(s), s)
	}
	if got := *StoredDeliveryError(new(b.LogText())); got != b.LogText() {
		t.Errorf("the delivery log shows %q", got)
	}
}

func TestTheRecordOfHeldBackAlertsHasALimit(t *testing.T) {
	e, rdb := newTestEmitter(t)
	p := HeldBackPayload{DestinationID: "d", Slot: 1}
	for i := range heldSubjects + 50 {
		ev := Event{Type: "user_login", ReferenceID: strconv.Itoa(i)}
		if err := recordHeldScript.Run(t.Context(), rdb, []string{p.key("held")}, heldSubject(ev), "1 user_login", heldSubjects, 60000).Err(); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.rdb.HLen(t.Context(), p.key("held")).Val(); n != heldSubjects+1 {
		t.Errorf("%d fields", n)
	}
	b, _, err := TakeHeldBack(t.Context(), rdb, p)
	if err != nil || b == nil || b.Total != heldSubjects+50 {
		t.Errorf("%+v, %v", b, err)
	}
}
