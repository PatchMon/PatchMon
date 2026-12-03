package client

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// ReportTooLargeError is a report the server, or a proxy in front of it,
// refused with 413 because of its size.
type ReportTooLargeError struct {
	Code       string
	Message    string
	LimitBytes int64
}

func (e *ReportTooLargeError) Error() string {
	return fmt.Sprintf("update request failed with status %d: %s", http.StatusRequestEntityTooLarge, e.Message)
}

func newReportTooLargeError(body []byte) *ReportTooLargeError {
	var parsed struct {
		Error      string `json:"error"`
		Code       string `json:"code"`
		LimitBytes int64  `json:"limit_bytes"`
	}
	e := &ReportTooLargeError{Message: "report too large"}
	if json.Unmarshal(body, &parsed) == nil && parsed.Error != "" {
		e.Code, e.Message, e.LimitBytes = parsed.Code, truncateResponse(parsed.Error, 300), parsed.LimitBytes
	}
	return e
}
