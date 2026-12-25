// Package logref builds the values the server logs in place of an agent's API ID.
package logref

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// AgentKey is the log field that carries Agent.
const AgentKey = "agent_ref"

const CalendarFeedPathPrefix = "/api/v1/calendar-feed/"

const (
	maxPath    = 512
	maxPayload = 64 << 10
)

var secretPath = regexp.MustCompile(`(?is)^(.*?/(?:(calendar-feed/)|ws/+status/+))(.*)$`)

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
	if len(p) > maxPath {
		return redactPath(strings.ToValidUTF8(p[:maxPath], "")) + "..."
	}
	return redactPath(p)
}

func redactPath(p string) string {
	m := secretPath.FindStringSubmatch(p)
	switch {
	case m == nil:
		return p
	case m[2] != "":
		return m[1] + "[redacted]"
	case m[3] == "" || m[3] == "summary":
		return p
	}
	return m[1] + Agent(strings.TrimRight(m[3], "/"))
}

// Payload returns a queue task's JSON payload with every API ID in it replaced by an agent reference.
func Payload(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	size := fmt.Sprintf("[%d bytes]", len(b))
	if len(b) > maxPayload || !json.Valid(b) {
		return size
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return size
	}
	switch v.(type) {
	case map[string]any, []any:
	default:
		return size
	}
	redact(v)
	out, err := json.Marshal(v)
	if err != nil {
		return size
	}
	return string(out)
}

func redact(v any) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			redact(e)
		}
	case map[string]any:
		ref := ""
		for k, e := range x {
			if !strings.EqualFold(k, "api_id") && !strings.EqualFold(k, "apiId") {
				redact(e)
				continue
			}
			delete(x, k)
			if id, ok := e.(string); ok && id != "" {
				ref = Agent(id)
			}
		}
		if ref != "" {
			x[AgentKey] = ref
		}
	}
}
