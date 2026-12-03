package client

import (
	"net/http"
	"testing"
)

func TestPatchOutboxKeepsResultsAnOutageRefused(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusInternalServerError, http.StatusServiceUnavailable} {
		if patchRejected(&patchStatusError{what: "patch output", status: status}) {
			t.Errorf("HTTP %d is treated as a permanent rejection; the result must stay in the outbox and be retried", status)
		}
	}
}
