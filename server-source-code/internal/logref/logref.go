// Package logref builds the values the server logs in place of an agent's API ID.
package logref

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// AgentKey is the log field that carries Agent.
const AgentKey = "agent_ref"

const (
	CalendarFeedPathPrefix = "/api/v1/calendar-feed/"
	wsStatusPathPrefix     = "/api/v1/ws/status/"
)

// Agent returns a short one-way reference to an API ID. The operator guide tells operators how to compute it.
func Agent(apiID string) string {
	if apiID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(apiID))
	return hex.EncodeToString(sum[:6])
}

// Path returns a request path without the credentials some routes carry in it.
func Path(p string) string {
	if strings.HasPrefix(p, CalendarFeedPathPrefix) {
		return CalendarFeedPathPrefix + "[redacted]"
	}
	if id, ok := strings.CutPrefix(p, wsStatusPathPrefix); ok && id != "" && id != "summary" {
		return wsStatusPathPrefix + Agent(id)
	}
	return p
}

// Payload returns a queue task's JSON payload with its API ID replaced by an agent reference.
func Payload(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return fmt.Sprintf("[%d bytes]", len(b))
	}
	for k, raw := range fields {
		if !strings.EqualFold(k, "api_id") {
			continue
		}
		delete(fields, k)
		var id string
		if json.Unmarshal(raw, &id) == nil && id != "" {
			fields[AgentKey], _ = json.Marshal(Agent(id))
		}
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return fmt.Sprintf("[%d bytes]", len(b))
	}
	return string(out)
}
