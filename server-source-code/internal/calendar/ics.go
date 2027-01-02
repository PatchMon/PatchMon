package calendar

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"

	ics "github.com/arran4/golang-ical"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	FeedHostNameLimit = 20
	maxNoteRunes      = 1000
)

type ICSOptions struct {
	Name    string
	Detail  string
	BaseURL string
	Now     time.Time
}

var statusLabels = map[Status]string{
	StatusScheduled:       "Scheduled",
	StatusPendingApproval: "Pending approval",
	StatusRunning:         "Running",
	StatusDone:            "Done",
	StatusFailed:          "Failed",
	StatusCancelled:       "Cancelled",
	StatusHeld:            "Held",
}

func EffectiveDetail(feed, max string) string {
	if feed == store.CalendarDetailFull && max == store.CalendarDetailFull {
		return store.CalendarDetailFull
	}
	return store.CalendarDetailMinimal
}

func cleanText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if unicode.IsControl(r) || r == ' ' || r == ' ' {
			return ' '
		}
		return r
	}, s)
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(cleanText(s)), " ")
}

func Summary(e Event, detail string) string {
	if detail == store.CalendarDetailFull {
		return oneLine(e.Title)
	}
	return oneLine(e.Minimal)
}

func Description(e Event, detail, baseURL string) string {
	var lines []string
	if l, ok := statusLabels[e.Status]; ok {
		lines = append(lines, "Status: "+l)
	}
	if e.Refs.PolicyName != "" {
		lines = append(lines, "Policy: "+oneLine(e.Refs.PolicyName))
	}
	if e.Refs.HostCount > 0 {
		lines = append(lines, "Hosts: "+hostsLabel(e.Refs.HostCount))
	}
	if e.Detail != "" {
		lines = append(lines, oneLine(e.Detail))
	}
	if detail == store.CalendarDetailFull {
		if names := hostNameList(e.Refs.HostNames, e.Refs.HostCount); names != "" {
			lines = append(lines, "Host names: "+names)
		}
		if n := strings.TrimSpace(cleanText(e.Notes)); n != "" {
			if r := []rune(n); len(r) > maxNoteRunes {
				n = string(r[:maxNoteRunes]) + "..."
			}
			lines = append(lines, "Notes: "+n)
		}
	}
	if baseURL != "" && e.Link != "" {
		lines = append(lines, "Open in PatchMon: "+baseURL+e.Link)
	}
	return strings.Join(lines, "\n")
}

func hostNameList(names []string, total int) string {
	if len(names) == 0 {
		return ""
	}
	shown := names
	if len(shown) > FeedHostNameLimit {
		shown = shown[:FeedHostNameLimit]
	}
	clean := make([]string, 0, len(shown))
	for _, n := range shown {
		clean = append(clean, oneLine(n))
	}
	out := strings.Join(clean, ", ")
	if total < len(names) {
		total = len(names)
	}
	if more := total - len(shown); more > 0 {
		out += fmt.Sprintf(" and %d more", more)
	}
	return out
}

func icsStatus(s Status) ics.ObjectStatus {
	switch s {
	case StatusCancelled:
		return ics.ObjectStatusCancelled
	case StatusScheduled, StatusPendingApproval:
		return ics.ObjectStatusTentative
	}
	return ics.ObjectStatusConfirmed
}

func WriteICS(w io.Writer, events []Event, o ICSOptions) error {
	cal := ics.NewCalendarFor("PatchMon")
	cal.SetMethod(ics.MethodPublish)
	cal.SetCalscale("GREGORIAN")
	cal.SetXWRCalName(oneLine(o.Name))
	cal.SetRefreshInterval("PT1H")
	cal.SetXPublishedTTL("PT1H")
	head := cal.Serialize(ics.WithNewLineWindows)
	bw := bufio.NewWriterSize(w, 32<<10)
	if _, err := io.WriteString(bw, strings.TrimSuffix(head, icsEnd)); err != nil {
		return err
	}
	cfg := &ics.SerializationConfiguration{MaxLength: 75, PropertyMaxLength: 75, NewLine: string(ics.WithNewLineWindows)}
	now := o.Now.UTC()
	for _, e := range events {
		ev := ics.NewEvent(oneLine(e.UID))
		ev.SetDtStampTime(now)
		if !e.Updated.IsZero() {
			ev.SetLastModifiedAt(e.Updated)
		}
		if e.AllDay {
			ev.SetAllDayStartAt(e.Start)
			ev.SetAllDayEndAt(e.End)
		} else {
			ev.SetStartAt(e.Start)
			ev.SetEndAt(e.End)
		}
		ev.SetSummary(Summary(e, o.Detail))
		ev.SetDescription(Description(e, o.Detail, o.BaseURL))
		ev.SetStatus(icsStatus(e.Status))
		ev.SetProperty(ics.ComponentPropertyCategories, string(e.Kind))
		if o.BaseURL != "" && e.Link != "" {
			ev.SetURL(o.BaseURL + e.Link)
		}
		if err := ev.SerializeTo(bw, cfg); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(bw, icsEnd); err != nil {
		return err
	}
	return bw.Flush()
}

const icsEnd = "END:VCALENDAR\r\n"

func FeedETag(events []Event, o ICSOptions) string {
	h := sha256.New()
	field := func(s string) {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(s)))
		_, _ = h.Write(n[:])
		_, _ = io.WriteString(h, s)
	}
	stamp := func(t time.Time) {
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(t.UnixNano()))
		_, _ = h.Write(b[:])
	}
	field(o.Name)
	field(o.Detail)
	field(o.BaseURL)
	field(strconv.Itoa(len(events)))
	for _, e := range events {
		field(e.UID)
		field(string(e.Kind))
		field(string(e.Status))
		field(e.Title)
		field(e.Minimal)
		field(e.Detail)
		field(e.Notes)
		field(e.Link)
		field(e.Refs.PolicyName)
		field(strconv.Itoa(e.Refs.HostCount))
		field(strconv.Itoa(len(e.Refs.HostNames)))
		for _, n := range e.Refs.HostNames {
			field(n)
		}
		field(strconv.FormatBool(e.AllDay))
		stamp(e.Start)
		stamp(e.End)
		stamp(e.Updated)
	}
	return `W/"` + hex.EncodeToString(h.Sum(nil)[:16]) + `"`
}
