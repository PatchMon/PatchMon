package commands

import (
	"fmt"
	"io"
	"net/http"
	"time"

	"patchmon-agent/internal/client"
)

// wsDialError names a refused handshake by its status. A licence refusal starts the hold wsLoop waits out.
func wsDialError(resp *http.Response, err error) error {
	if resp == nil {
		return err
	}
	var body []byte
	if resp.Body != nil {
		body, _ = io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}
	if refusal := client.ObserveLicenceRefusal(resp.StatusCode, resp.Header, body); refusal != nil {
		return fmt.Errorf("%w: next attempt in %s", refusal, client.LicenceHoldRemaining().Round(time.Minute))
	}
	switch code := resp.StatusCode; {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return fmt.Errorf("server rejected the agent credentials (HTTP %d): %w", code, err)
	case code >= 500:
		return fmt.Errorf("server temporarily unavailable (HTTP %d): %w", code, err)
	default:
		return fmt.Errorf("server refused the connection (HTTP %d): %w", code, err)
	}
}
