package logger

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestPathsAreLoggedWithoutAPIIDs(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{ReplaceAttr: redactPath}))
	log.With("path", "/api/v1/ws/status/patchmon_0123456789abcdef").Info("auth success", "path", "/api/v1/ws/status/patchmon_0123456789abcdef", "user_id", "u")
	log.Info("other", "path", "/api/v1/hosts")
	got := buf.String()
	if strings.Contains(got, "patchmon_") || !strings.Contains(got, "user_id=u") || !strings.Contains(got, "path=/api/v1/hosts\n") {
		t.Errorf("log = %s", got)
	}
}
