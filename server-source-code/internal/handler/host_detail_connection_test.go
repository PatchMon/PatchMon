package handler

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
)

func TestAttachConnectionAddsLiveStatusToHostDetail(t *testing.T) {
	reg := agentregistry.New()
	reg.Register("up", true, "")
	reg.Register("down", true, "")
	reg.Unregister("down")

	up := map[string]interface{}{"api_id": "up"}
	attachConnection(up, reg, "")
	got, ok := up["ws_status"].(wsStatusResponse)
	if !ok || !got.Connected || !got.Secure || got.DisconnectedSecondsAgo != nil {
		t.Fatalf("connected host: %#v", up["ws_status"])
	}

	down := map[string]interface{}{"api_id": "down"}
	attachConnection(down, reg, "")
	got, ok = down["ws_status"].(wsStatusResponse)
	if !ok || got.Connected || got.Secure || got.DisconnectedSecondsAgo == nil {
		t.Fatalf("disconnected host: %#v", down["ws_status"])
	}

	never := map[string]interface{}{"api_id": "never"}
	attachConnection(never, reg, "")
	got, ok = never["ws_status"].(wsStatusResponse)
	if !ok || got.Connected || got.DisconnectedSecondsAgo != nil {
		t.Fatalf("unknown host: %#v", never["ws_status"])
	}
}

func TestAttachConnectionSkipsWithoutRegistryOrAPIID(t *testing.T) {
	noID := map[string]interface{}{"api_id": ""}
	attachConnection(noID, agentregistry.New(), "")
	if _, ok := noID["ws_status"]; ok {
		t.Fatal("ws_status set for a host without an api_id")
	}

	noRegistry := map[string]interface{}{"api_id": "up"}
	attachConnection(noRegistry, nil, "")
	attachConnection(noRegistry, &recordingAgents{}, "")
	if _, ok := noRegistry["ws_status"]; ok {
		t.Fatal("ws_status set without a connection source")
	}
}

func TestAttachConnectionIgnoresAgentsOfAnotherContext(t *testing.T) {
	reg := agentregistry.New()
	reg.Register("shared", true, "one.example")

	other := map[string]interface{}{"api_id": "shared"}
	attachConnection(other, reg, "two.example")
	got, ok := other["ws_status"].(wsStatusResponse)
	if !ok || got.Connected || got.Secure {
		t.Fatalf("agent of another context leaked: %#v", other["ws_status"])
	}

	own := map[string]interface{}{"api_id": "shared"}
	attachConnection(own, reg, "one.example")
	if got, _ := own["ws_status"].(wsStatusResponse); !got.Connected {
		t.Fatalf("own agent not connected: %#v", own["ws_status"])
	}
}
