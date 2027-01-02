package main

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
)

func TestSchedulerAgentChecksMatchTheContextHost(t *testing.T) {
	const scope = "ctx1.example.test"
	reg := agentregistry.New()
	reg.Register("api-named", true, scope, "cap")
	reg.Register("api-plain", true, "", "cap")
	reg.Register("api-gone", true, scope, "cap")
	reg.Unregister("api-gone")

	for _, tc := range []struct {
		name, apiID, contextHost string
		want                     bool
	}{
		{"same host", "api-named", scope, true},
		{"header case and spacing", "api-named", " CTX1.Example.Test ", true},
		{"another context", "api-named", "ctx2.example.test", false},
		{"no context host, agent in one", "api-named", "", false},
		{"no context on either side", "api-plain", "", true},
		{"context host, agent without one", "api-plain", "patchmon.example.test", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := schedulerHostOnline(reg, tc.apiID, tc.contextHost); got != tc.want {
				t.Errorf("online = %v, want %v", got, tc.want)
			}
			if _, got := schedulerHostConnectedAt(reg, tc.apiID, tc.contextHost); got != tc.want {
				t.Errorf("connected at = %v, want %v", got, tc.want)
			}
			if got := schedulerHostCapability(reg, tc.apiID, tc.contextHost, "cap"); got != tc.want {
				t.Errorf("capability = %v, want %v", got, tc.want)
			}
		})
	}
	if schedulerHostCapability(reg, "api-named", scope, "other") {
		t.Error("a capability the agent did not announce")
	}
	if schedulerHostOnline(reg, "api-gone", scope) || schedulerHostCapability(reg, "api-gone", scope, "cap") {
		t.Error("a disconnected agent is not online")
	}
	if schedulerHostOnline(reg, "api-unknown", "") {
		t.Error("an unknown agent is not online")
	}
}
