package commands

import (
	"fmt"
	"net/http"
)

// wsDialError names a refused handshake by its status. wsLoop retries every outcome alike.
func wsDialError(resp *http.Response, err error) error {
	if resp == nil {
		return err
	}
	if resp.Body != nil {
		_ = resp.Body.Close()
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
