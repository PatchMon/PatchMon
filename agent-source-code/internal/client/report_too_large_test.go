package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"patchmon-agent/pkg/models"
)

func TestSendUpdateReturnsTypedErrorOn413(t *testing.T) {
	cases := []struct {
		name      string
		body      string
		wantCode  string
		wantLimit int64
	}{
		{"server", `{"error":"Report exceeds the 5mb AGENT_UPDATE_BODY_LIMIT.","code":"report_body_too_large","limit_bytes":5242880}`, "report_body_too_large", 5242880},
		{"proxy", `<html><body>413 Request Entity Too Large</body></html>`, "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := newTestClient(t, srv.URL)
			_, err := c.SendUpdate(context.Background(), &models.ReportPayload{})
			var tooLarge *ReportTooLargeError
			if !errors.As(err, &tooLarge) {
				t.Fatalf("err = %v, want *ReportTooLargeError", err)
			}
			if tooLarge.Code != tc.wantCode || tooLarge.LimitBytes != tc.wantLimit {
				t.Errorf("got code %q limit %d, want %q %d", tooLarge.Code, tooLarge.LimitBytes, tc.wantCode, tc.wantLimit)
			}
		})
	}
}
