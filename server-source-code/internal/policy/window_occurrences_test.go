package policy

import (
	"testing"
	"time"
)

func recurring(rec string) ScheduleSettings {
	return ScheduleSettings{Trigger: "recurring", Recurrence: &rec}
}

func TestWindowOccurrencesWeeklyMatchesOpenWindow(t *testing.T) {
	s := recurring("weekly")
	s.Weekdays = []int32{int32(time.Tuesday), int32(time.Saturday)}
	start, mins := "22:30", int32(120)
	s.WindowStart, s.WindowMinutes = &start, &mins
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 1, 0)
	got := WindowOccurrences(s, from, to, loc, 100)
	if len(got) != 10 {
		t.Fatalf("got %d occurrences, want 10 (Feb 28 still open at from): %v", len(got), got)
	}
	for _, at := range got {
		open, ok := OpenWindow(s, at.Add(time.Minute), loc)
		if !ok || !open.Equal(at) {
			t.Errorf("OpenWindow(%v) = %v, %v; want the same start", at, open, ok)
		}
		if l := at.In(loc); l.Hour() != 22 || l.Minute() != 30 {
			t.Errorf("occurrence %v is not 22:30 London time", l)
		}
	}
}

func TestWindowOccurrencesSpringForwardGap(t *testing.T) {
	s := recurring("daily")
	start := "01:30"
	s.WindowStart = &start
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC)
	got := WindowOccurrences(s, from, from.Add(24*time.Hour), loc, 10)
	if len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	if l := got[0].In(loc); l.Hour() != 2 || l.Minute() != 30 {
		t.Errorf("start in the spring-forward gap = %v, want 02:30 BST", l)
	}
}

func TestWindowOccurrencesPatchTuesdayOffset(t *testing.T) {
	s := recurring("patch_tuesday")
	off := int32(2)
	s.OffsetDays = &off
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	got := WindowOccurrences(s, from, from.AddDate(0, 3, 0), time.UTC, 10)
	want := []time.Time{
		time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 2, 12, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 3, 12, 0, 0, 0, 0, time.UTC),
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if !got[i].Equal(want[i]) {
			t.Errorf("occurrence %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestWindowOccurrencesNthWeekdayAndOverlap(t *testing.T) {
	s := recurring("monthly_nth_weekday")
	nth, wd := NthLast, int32(time.Friday)
	start, mins := "23:00", int32(180)
	s.Nth, s.Weekday, s.WindowStart, s.WindowMinutes = &nth, &wd, &start, &mins
	from := time.Date(2026, 5, 30, 0, 30, 0, 0, time.UTC)
	got := WindowOccurrences(s, from, from.Add(time.Hour), time.UTC, 10)
	if len(got) != 1 || !got[0].Equal(time.Date(2026, 5, 29, 23, 0, 0, 0, time.UTC)) {
		t.Fatalf("a window still open at from must be returned, got %v", got)
	}
}

func TestWindowOccurrencesNotRecurringAndLimit(t *testing.T) {
	if got := WindowOccurrences(ScheduleSettings{Trigger: "on_available"}, time.Now(), time.Now().Add(time.Hour), nil, 10); got != nil {
		t.Errorf("on_available returned %v", got)
	}
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if got := WindowOccurrences(recurring("daily"), from, from.AddDate(0, 0, 30), time.UTC, 5); len(got) != 5 {
		t.Errorf("limit not applied: %d", len(got))
	}
}
