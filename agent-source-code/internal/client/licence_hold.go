package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"patchmon-agent/internal/logutil"

	"github.com/go-resty/resty/v2"
)

const (
	licenceHoldBase  = 6 * time.Hour
	licenceHoldMax   = 24 * time.Hour
	licenceHoldFloor = 10 * time.Minute
)

// ErrLicenceHeld is returned for a request that was not sent because the server refused this host under its licence.
var ErrLicenceHeld = errors.New("held back by a licence refusal")

// LicenceRefusedError is a 402 from the server that refuses the whole host: over the host limit or read-only.
type LicenceRefusedError struct {
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *LicenceRefusedError) Error() string {
	return fmt.Sprintf("server refused this host under its licence (%s): %s", e.Code, e.Message)
}

type licenceHoldState struct {
	mu       sync.Mutex
	refusals int
	until    time.Time
	now      func() time.Time
	jitter   func(time.Duration) time.Duration
}

var licenceHold = &licenceHoldState{now: time.Now, jitter: holdJitter}

func holdJitter(wait time.Duration) time.Duration {
	return rand.N(wait/10 + 1)
}

func (h *licenceHoldState) refused(hint time.Duration) time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refusals++
	wait := licenceHoldMax
	if hint > 0 {
		wait = min(max(hint, licenceHoldFloor), licenceHoldMax)
	} else if h.refusals <= 3 {
		wait = min(licenceHoldBase<<(h.refusals-1), licenceHoldMax)
	}
	h.until = h.now().Add(wait + h.jitter(wait))
	return h.until
}

func (h *licenceHoldState) lifted() {
	h.mu.Lock()
	h.refusals, h.until = 0, time.Time{}
	h.mu.Unlock()
}

func (h *licenceHoldState) retryNow() {
	h.mu.Lock()
	h.until = time.Time{}
	h.mu.Unlock()
}

func (h *licenceHoldState) remaining() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.until.IsZero() {
		return 0
	}
	return max(h.until.Sub(h.now()), 0)
}

// LicenceHoldRemaining is how long requests to the server stay held after a licence refusal; zero when not held.
func LicenceHoldRemaining() time.Duration {
	return licenceHold.remaining()
}

// RetryLicenceNow lets the next request through at once, for a report an operator asked for.
func RetryLicenceNow() {
	licenceHold.retryNow()
}

func licenceHeldError() error {
	wait := licenceHold.remaining()
	if wait <= 0 {
		return nil
	}
	return fmt.Errorf("%w: next attempt in %s; restart the agent to try now", ErrLicenceHeld, wait.Round(time.Minute))
}

func isHostRefusalCode(code string) bool {
	switch code {
	case "host_limit_reached", "module_limit_reached", "host_read_only":
		return true
	}
	return false
}

func parseLicenceRefusal(status int, header http.Header, body []byte) *LicenceRefusedError {
	if status != http.StatusPaymentRequired {
		return nil
	}
	var parsed struct {
		Error      string `json:"error"`
		Code       string `json:"code"`
		RetryAfter int64  `json:"retry_after_seconds"`
	}
	if json.Unmarshal(body, &parsed) != nil || !isHostRefusalCode(parsed.Code) {
		return nil
	}
	hint := time.Duration(parsed.RetryAfter) * time.Second
	if secs, err := strconv.ParseInt(strings.TrimSpace(header.Get("Retry-After")), 10, 64); err == nil && secs > 0 {
		hint = time.Duration(secs) * time.Second
	}
	if hint < 0 || hint > licenceHoldMax {
		hint = licenceHoldMax
	}
	return &LicenceRefusedError{Code: parsed.Code, Message: logutil.Sanitize(truncateResponse(parsed.Error, 300)), RetryAfter: hint}
}

// ObserveLicenceRefusal starts the hold when a response refuses the whole host under the licence,
// and returns the refusal; it returns nil for every other response.
func ObserveLicenceRefusal(status int, header http.Header, body []byte) *LicenceRefusedError {
	e := parseLicenceRefusal(status, header, body)
	if e != nil {
		licenceHold.refused(e.RetryAfter)
	}
	return e
}

func licenceRefusalOf(resp *resty.Response) *LicenceRefusedError {
	return parseLicenceRefusal(resp.StatusCode(), resp.Header(), resp.Body())
}

func isResultURL(url string) bool {
	return strings.Contains(url, "/patching/runs/") || strings.Contains(url, "/hosts/reboots/")
}

func isCheckInURL(url string) bool {
	return strings.HasSuffix(url, "/hosts/ping") || strings.HasSuffix(url, "/hosts/update")
}
