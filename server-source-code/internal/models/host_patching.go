package models

import "time"

// HostPatching explains how a host is patched and what stands in the way of patching it now.
type HostPatching struct {
	HostID             string
	PolicyID           string
	PolicyName         string
	PolicyVia          string
	PolicyGroupID      string
	PolicyGroupName    string
	Trigger            string
	Scope              string
	SecondPerson       bool
	RebootPolicy       string
	Window             *HostPatchWindow
	NextWindow         *HostPatchWindow
	Next               HostPatchNext
	AssistantRunStarts *time.Time
	Blockers           []HostPatchBlocker
	Warnings           []HostPatchBlocker
}

// HostPatchWindow is one occurrence of a maintenance window.
type HostPatchWindow struct {
	Start    time.Time
	End      time.Time
	Timezone string
}

// HostPatchNext is what PatchMon does next to a host by itself.
type HostPatchNext struct {
	Kind          string
	RunID         string
	Start         *time.Time
	End           *time.Time
	NotBefore     bool
	NeedsApproval bool
	SecurityOnly  bool
}

// HostPatchBlocker is a reason an update cannot start now. Detail can hold text from hosts and users.
type HostPatchBlocker struct {
	Code   string
	RunID  string
	Detail string
}
