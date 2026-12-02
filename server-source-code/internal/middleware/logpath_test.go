package middleware

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLogPathRedactsCalendarFeedSecret(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/v1/calendar-feed/0d6c1f3e-0000-4000-8000-000000000000/c2VjcmV0LXNlY3JldA.ics", nil)
	got := LogPath(r)
	if strings.Contains(got, "c2VjcmV0") || strings.Contains(got, "0d6c1f3e") {
		t.Errorf("LogPath leaked the feed path: %q", got)
	}
	if p := RedactPath("/api/v1/hosts"); p != "/api/v1/hosts" {
		t.Errorf("unrelated path changed: %q", p)
	}
}
