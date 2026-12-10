package main

import (
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func schedulerHostOnline(reg *agentregistry.Registry, apiID, contextHost string) bool {
	return reg.IsConnected(apiID) && hostctx.SameContextHost(reg.Get(apiID).Scope, contextHost)
}

func schedulerHostConnectedAt(reg *agentregistry.Registry, apiID, contextHost string) (time.Time, bool) {
	info := reg.Get(apiID)
	if !hostctx.SameContextHost(info.Scope, contextHost) || info.LastConnectedAt == nil {
		return time.Time{}, false
	}
	return *info.LastConnectedAt, true
}

func schedulerHostCapability(reg *agentregistry.Registry, apiID, contextHost, capability string) bool {
	info := reg.Get(apiID)
	return hostctx.SameContextHost(info.Scope, contextHost) && info.HasCapability(capability)
}
