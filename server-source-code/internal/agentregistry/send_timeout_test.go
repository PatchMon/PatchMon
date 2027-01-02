package agentregistry

import (
	"errors"
	"testing"
	"time"
)

func TestSendJSONWithTimeoutGivesUpOnABusyConnection(t *testing.T) {
	r := New()
	conn, _ := newAgentSocket(t)
	e := &agentConn{ws: conn}
	r.mu.Lock()
	r.conns["api"] = e
	r.mu.Unlock()
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	start := time.Now()
	if err := r.SendJSONWithTimeout("api", map[string]string{"type": "x"}, 50*time.Millisecond); !errors.Is(err, ErrSendTimeout) {
		t.Fatalf("err %v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("took %s", took)
	}
}
