package client

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-resty/resty/v2"
)

const (
	busyAttempts = 3
	busyWaitMax  = time.Minute
)

// ErrServerBusy is a 503 for a host report. The next check-in sends the report again.
var ErrServerBusy = errors.New("update request failed with status 503")

// againWhenBusy repeats a request the server answered with a 503 and a Retry-After, up to busyAttempts times while ctx allows.
func againWhenBusy(ctx context.Context, send func() (*resty.Response, error)) (*resty.Response, error) {
	for attempt := 1; ; attempt++ {
		resp, err := send()
		if err != nil || attempt == busyAttempts || resp.StatusCode() != http.StatusServiceUnavailable {
			return resp, err
		}
		seconds, err := strconv.Atoi(strings.TrimSpace(resp.Header().Get("Retry-After")))
		if err != nil || seconds < 0 {
			return resp, nil
		}
		select {
		case <-ctx.Done():
			return resp, nil
		case <-time.After(min(time.Duration(seconds)*time.Second, busyWaitMax)):
		}
		if agentStopping() {
			return resp, nil
		}
	}
}
