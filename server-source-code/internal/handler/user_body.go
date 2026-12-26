package handler

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
)

const (
	// Both waits of a request together end before the browser gives up after 10 seconds.
	userBodyWait = 4 * time.Second
	userBodySlow = 2 * time.Second
	// userValueSize is about what one JSON value takes in memory once decoded.
	userValueSize = 300
)

// userLane is the memory for requests over 64 KB that are not from agents.
var userLane = agentLane{userBudget(2 * memoryUnit()), userBudget(4 * memoryUnit())}

func userBudget(limit int64) *bodyBudget {
	b := newBodyBudget(limit)
	b.wait, b.slow = userBodyWait, userBodySlow
	return b
}

// DecodeJSON reads the body of a request that is not from an agent into v, within the limits for JSON. A body over 64 KB needs a place in
// userLane, which the request keeps until its handler has returned.
func DecodeJSON(r *http.Request, v any) error {
	limit := middleware.BodyLimitOf(r.Context())
	if (r.ContentLength >= 0 && r.ContentLength <= freeBody) || (limit > 0 && limit <= freeBody) {
		return jsonlimit.Decode(r, v)
	}
	raw, release, err := readAgentBody(r, userLane.bodies)
	defer release()
	switch {
	case errors.Is(err, errServerBusy):
		return jsonlimit.Busy(r)
	case err != nil:
		return err
	case len(raw) <= freeBody:
		r.Body = io.NopCloser(bytes.NewReader(raw))
		return jsonlimit.Decode(r, v)
	}
	values, err := jsonlimit.Values(r, raw)
	if err != nil {
		return err
	}
	done, err := waitForMemory(r, userLane.decoded, textCopies*int64(len(raw))+userValueSize*int64(values))
	if err != nil {
		return jsonlimit.Busy(r)
	}
	if !middleware.WhenServed(r.Context(), done) {
		defer done()
	}
	return jsonlimit.Unmarshal(r, raw, v)
}
