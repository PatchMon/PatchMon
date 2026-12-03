package commands

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"patchmon-agent/internal/client"
)

const (
	reportBackoffBase = time.Hour
	reportBackoffMax  = 12 * time.Hour
)

var errReportHeld = errors.New("report held back")

type reportSizeBackoff struct {
	mu       sync.Mutex
	failures int
	until    time.Time
	now      func() time.Time
}

var reportBackoff = &reportSizeBackoff{now: time.Now}

func isReportTooLarge(err error) bool {
	var tooLarge *client.ReportTooLargeError
	return errors.As(err, &tooLarge)
}

// observe doubles the hold after each size refusal and lifts it after a
// delivered report; other failures leave it as it is.
func (b *reportSizeBackoff) observe(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case err == nil:
		b.failures, b.until = 0, time.Time{}
	case isReportTooLarge(err):
		b.failures++
		wait := reportBackoffMax
		if b.failures <= 5 {
			wait = min(reportBackoffBase<<(b.failures-1), reportBackoffMax)
		}
		b.until = b.now().Add(wait)
		logger.WithFields(map[string]interface{}{
			"refusals":   b.failures,
			"next_retry": b.until.Format(time.RFC3339),
		}).Warn("Server refused the report as too large; holding back scheduled reports")
	}
}

func (b *reportSizeBackoff) heldError() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.until.IsZero() || !b.now().Before(b.until) {
		return nil
	}
	return fmt.Errorf("%w until %s: the server refused the last report as too large; use Fetch Report on the host page to retry now",
		errReportHeld, b.until.Format(time.RFC3339))
}
