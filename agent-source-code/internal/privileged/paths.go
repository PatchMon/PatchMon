package privileged

// Fixed locations shared by the agent, the helper and harden.
const (
	User           = "patchmon"
	Group          = "patchmon"
	SocketPath     = "/run/patchmon/helper.sock"
	ConfigDir      = "/etc/patchmon"
	PolicyPath     = "/etc/patchmon/policy.yaml"
	MarkerPath     = "/etc/patchmon/.privsep"
	MachineIDPath  = "/etc/patchmon/machine-id"
	StateDir       = "/var/lib/patchmon"
	UpdateDir      = "/var/lib/patchmon/update"
	StagedAgent    = "/var/lib/patchmon/update/patchmon-agent.new"
	SSGStageDir    = "/var/lib/patchmon/update/ssg"
	SSGContentDir  = "/usr/local/share/patchmon/ssg"
	CacheDir       = "/var/cache/patchmon"
	APKSecDBDir    = "/var/cache/patchmon/apk-secdb"
	AgentService   = "patchmon-agent"
	HelperService  = "patchmon-helper"
	MaxStagedBytes = 256 << 20
)
