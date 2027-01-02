package middleware

import (
	"net/http"

	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
)

const CalendarFeedPathPrefix = logref.CalendarFeedPathPrefix

func LogPath(r *http.Request) string {
	return RedactPath(r.URL.Path)
}

func RedactPath(p string) string {
	return logref.Path(p)
}
