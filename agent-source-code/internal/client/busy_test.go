package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patchmon-agent/pkg/models"
)

func TestComplianceUploadIsSentAgainWhenTheServerIsBusy(t *testing.T) {
	for _, tc := range []struct {
		name       string
		retryAfter string
		busy       int32
		status     int
		ctxLimit   time.Duration
		hits       int32
		ok         bool
	}{
		{"busy once", "0", 1, 503, time.Minute, 2, true},
		{"busy for too long", "0", 99, 503, time.Minute, 3, false},
		{"no Retry-After", "", 99, 503, time.Minute, 1, false},
		{"another error", "0", 99, 500, time.Minute, 1, false},
		{"no time left to wait", "30", 99, 503, 200 * time.Millisecond, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if hits.Add(1) <= tc.busy {
					if tc.retryAfter != "" {
						w.Header().Set("Retry-After", tc.retryAfter)
					}
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(`{"error":"The server is busy with other large requests. Try again later."}`))
					return
				}
				_, _ = w.Write([]byte(`{"message":"ok","scans_received":1}`))
			}))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), tc.ctxLimit)
			defer cancel()
			resp, err := newTestClient(t, srv.URL).SendComplianceData(ctx, &models.CompliancePayload{})
			if tc.ok != (err == nil) || tc.ok && resp.ScansReceived != 1 {
				t.Errorf("response %+v, err %v", resp, err)
			}
			if !tc.ok && !strings.Contains(err.Error(), "The server is busy") {
				t.Errorf("the reason is lost: %v", err)
			}
			if hits.Load() != tc.hits {
				t.Errorf("%d uploads, want %d", hits.Load(), tc.hits)
			}
		})
	}
}
