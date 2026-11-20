package middleware

import (
	"net/http"
	"strings"
)

const CalendarFeedPathPrefix = "/api/v1/calendar-feed/"

func LogPath(r *http.Request) string {
	return RedactPath(r.URL.Path)
}

func RedactPath(p string) string {
	if strings.HasPrefix(p, CalendarFeedPathPrefix) {
		return CalendarFeedPathPrefix + "[redacted]"
	}
	return p
}
