package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestSendPatchFinalRetries(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		wantPosts int32
		wantErr   bool
	}{
		{name: "proxy answers for a restarting server", status: http.StatusBadGateway, wantPosts: 6},
		{name: "rate limited", status: http.StatusTooManyRequests, wantPosts: 6},
		{name: "rejected run is not retried", status: http.StatusNotFound, wantPosts: 1, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var posts atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if posts.Add(1) <= 5 {
					w.WriteHeader(tt.status)
				}
			}))
			defer srv.Close()

			c := newTestClient(t, srv.URL)
			c.client.SetRetryWaitTime(time.Millisecond)
			err := c.SendPatchFinal(context.Background(), "run-1", "completed", "output", "", nil)
			if (err != nil) != tt.wantErr {
				t.Fatalf("SendPatchFinal() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got := posts.Load(); got != tt.wantPosts {
				t.Fatalf("posts = %d, want %d", got, tt.wantPosts)
			}
		})
	}
}

func TestSendPatchFinalStopsWithContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := newTestClient(t, srv.URL).SendPatchFinal(ctx, "run-1", "completed", "", "", nil); err == nil {
		t.Fatal("expected an error once the context ended")
	}
}
