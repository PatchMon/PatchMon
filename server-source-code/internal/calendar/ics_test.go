package calendar

import (
	"bytes"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	ics "github.com/arran4/golang-ical"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const nastyHost = `web,01;prod\edge` + "\n" + `INJECTED:VALUE`

func sampleEvents() []Event {
	start := time.Date(2026, 11, 20, 22, 0, 0, 0, time.UTC)
	policyName := `Prod; "core", tier\1` + "\r\nSUMMARY:evil"
	names := []string{nastyHost}
	for i := 0; i < 24; i++ {
		names = append(names, "host-"+strings.Repeat("x", 3)+string(rune('a'+i)))
	}
	return []Event{
		{UID: "patch_run-b1@ctx.example.com", Kind: KindPatchRun, Title: "Patch run: " + policyName + " (25 hosts)", Minimal: "Patch run: " + policyName + " (25 hosts)",
			Start: start, End: start.Add(time.Hour), Status: StatusFailed, Link: "/patching/runs/r1",
			Refs:  Refs{PolicyName: policyName, HostCount: 30, HostNames: names},
			Notes: "apt failed on " + nastyHost + " " + strings.Repeat("long note ", 30), Updated: start},
		{UID: "alert-a1@ctx.example.com", Kind: KindAlert, Title: "Alert: Host " + nastyHost + " is offline", Minimal: "Alert: host down (critical)",
			Start: start, End: start.Add(15 * time.Minute), Status: StatusRunning, Link: "/reporting"},
	}
}

func render(t *testing.T, detail string) string {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteICS(&buf, sampleEvents(), ICSOptions{Name: "Ops, nightly; feed", Detail: detail, BaseURL: "https://ctx.example.com", Now: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func unfold(s string) string {
	return strings.ReplaceAll(s, "\r\n ", "")
}

func TestWriteICSFoldsAndUsesCRLF(t *testing.T) {
	out := render(t, store.CalendarDetailFull)
	if !strings.HasSuffix(out, "END:VCALENDAR\r\n") {
		t.Fatalf("missing CRLF terminator")
	}
	for _, line := range strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n") {
		if len(line) > 75 {
			t.Errorf("line longer than 75 octets (%d): %q", len(line), line)
		}
		if strings.ContainsAny(line, "\r\n") {
			t.Errorf("bare CR or LF inside a line: %q", line)
		}
	}
	for _, want := range []string{"X-WR-CALNAME:Ops\\, nightly\\; feed", "REFRESH-INTERVAL;VALUE=DURATION:PT1H", "X-PUBLISHED-TTL:PT1H", "METHOD:PUBLISH", "DTSTART:20261120T220000Z"} {
		if !strings.Contains(unfold(out), want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestWriteICSEscapingRoundTrips(t *testing.T) {
	out := render(t, store.CalendarDetailFull)
	if strings.Contains(unfold(out), "\r\nSUMMARY:evil") || strings.Contains(unfold(out), "\r\nINJECTED:VALUE") {
		t.Fatalf("a name injected a property line:\n%s", out)
	}
	cal, err := ics.ParseCalendar(strings.NewReader(out))
	if err != nil {
		t.Fatalf("our output does not parse: %v", err)
	}
	evs := cal.Events()
	if len(evs) != 2 {
		t.Fatalf("parsed %d events", len(evs))
	}
	summary := evs[0].GetProperty(ics.ComponentPropertySummary)
	if summary == nil || ics.FromText(summary.Value) != `Patch run: Prod; "core", tier\1 SUMMARY:evil (25 hosts)` {
		t.Errorf("summary did not round-trip: %v", summary)
	}
	desc := ics.FromText(evs[0].GetProperty(ics.ComponentPropertyDescription).Value)
	if !strings.Contains(desc, `Host names: web,01;prod\edge INJECTED:VALUE, host-`) {
		t.Errorf("host name did not round-trip in description: %q", desc)
	}
	if !strings.Contains(desc, "and 10 more") {
		t.Errorf("host list not capped at %d with a remainder: %q", FeedHostNameLimit, desc)
	}
	if !strings.Contains(desc, "Open in PatchMon: https://ctx.example.com/patching/runs/r1") {
		t.Errorf("link missing: %q", desc)
	}
	if u := evs[0].GetProperty(ics.ComponentPropertyUniqueId); u == nil || u.Value != "patch_run-b1@ctx.example.com" {
		t.Errorf("uid = %v", u)
	}
}

func TestWriteICSMinimalNeverLeaksHostNames(t *testing.T) {
	out := unfold(render(t, store.CalendarDetailMinimal))
	for _, leak := range []string{"web", "prod\\\\edge", "INJECTED", "host-xxx", "apt failed", "long note", "Host names", "Notes:"} {
		if strings.Contains(out, leak) {
			t.Errorf("minimal feed contains %q:\n%s", leak, out)
		}
	}
	if strings.Contains(out, "LOCATION") {
		t.Errorf("minimal feed sets LOCATION")
	}
	if !strings.Contains(out, "SUMMARY:Alert: host down (critical)") {
		t.Errorf("alert did not use its minimal title:\n%s", out)
	}
	if !strings.Contains(out, "Hosts: 30 hosts") {
		t.Errorf("host count missing from minimal description")
	}
}

func TestEffectiveDetail(t *testing.T) {
	cases := []struct{ feed, max, want string }{
		{store.CalendarDetailFull, store.CalendarDetailFull, store.CalendarDetailFull},
		{store.CalendarDetailFull, store.CalendarDetailMinimal, store.CalendarDetailMinimal},
		{store.CalendarDetailMinimal, store.CalendarDetailFull, store.CalendarDetailMinimal},
		{"bogus", store.CalendarDetailFull, store.CalendarDetailMinimal},
	}
	for _, c := range cases {
		if got := EffectiveDetail(c.feed, c.max); got != c.want {
			t.Errorf("EffectiveDetail(%q, %q) = %q, want %q", c.feed, c.max, got, c.want)
		}
	}
}

func TestWriteICSMultibyteEscapingFoldingAndTruncation(t *testing.T) {
	start := time.Date(2026, 11, 20, 22, 0, 0, 0, time.UTC)
	note := strings.Repeat("日本語é", 400)
	ev := Event{UID: "patch_run-mb@ctx.example.com", Kind: KindPatchRun, Title: "Patch run: Prod; 東京, ünïcode\\ 🚀 " + strings.Repeat("ß", 60),
		Start: start, End: start.Add(time.Hour), Status: StatusFailed, Link: "/patching/runs/r1",
		Refs: Refs{PolicyName: "Prod; 東京, ünïcode", HostCount: 1, HostNames: []string{"ホスト,1"}}, Notes: note}
	ev.Minimal = ev.Title
	var buf bytes.Buffer
	if err := WriteICS(&buf, []Event{ev}, ICSOptions{Name: "日本", Detail: store.CalendarDetailFull, Now: start}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, line := range strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n") {
		if len(line) > 75 {
			t.Errorf("line longer than 75 octets (%d): %q", len(line), line)
		}
		if !utf8.ValidString(line) {
			t.Errorf("fold split a rune: %q", line)
		}
	}
	flat := unfold(out)
	for _, want := range []string{`SUMMARY:Patch run: Prod\; 東京\, ünïcode\\ 🚀`, `Policy: Prod\; 東京\, ünïcode`, `Host names: ホスト\,1`} {
		if !strings.Contains(flat, want) {
			t.Errorf("missing %q in\n%s", want, flat)
		}
	}
	desc := Description(ev, store.CalendarDetailFull, "")
	if !utf8.ValidString(desc) {
		t.Fatalf("description is not valid UTF-8")
	}
	i := strings.Index(desc, "Notes: ")
	got := strings.TrimSuffix(desc[i+len("Notes: "):], "...")
	if utf8.RuneCountInString(got) != maxNoteRunes || !strings.HasSuffix(desc, "...") || !strings.HasPrefix(note, got) {
		t.Errorf("notes cut to %d runes, want %d", utf8.RuneCountInString(got), maxNoteRunes)
	}
}
