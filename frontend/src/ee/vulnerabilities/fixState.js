export const FIX_STATES = {
	fixable: { label: "Fix available", badge: "badge-success", hex: "#10B981" },
	reboot_required: {
		label: "Restart to apply",
		badge: "badge-primary",
		hex: "#3B82F6",
	},
	not_offered: {
		label: "Fix not in your repositories",
		short: "Fix not in your repos",
		badge: "badge-warning",
		hex: "#F59E0B",
	},
	no_fix: { label: "No fix yet", badge: "badge-danger", hex: "#EF4444" },
	unconfirmed: {
		label: "Awaiting distro fix",
		badge: "badge-secondary",
		hex: "#94A3B8",
	},
	mitigated: { label: "Mitigated", badge: "badge-secondary", hex: "#64748B" },
	resolved: { label: "Resolved", badge: "badge-secondary" },
};

export const FIX_TEXT = {
	fixable: "The repositories of these hosts offer the update.",
	reboot_required:
		"The update is installed, but the old version is still running. Restart the host to use it.",
	not_offered:
		"A fixed version exists, but the repositories of these hosts do not offer it. Refresh the package lists, or turn on the repository that has it. Until then, limit who can reach the program.",
	no_fix:
		"Nobody has published a fixed version yet. Until then, limit who can reach the program, turn off the affected feature, or remove the package if you do not need it.",
	unconfirmed:
		"The distribution has not said yet whether it is affected or when it fixes this.",
};

export const fixLabel = (state) =>
	FIX_STATES[state]?.short ?? FIX_STATES[state]?.label ?? null;

export const FIX_FILTER_STATES = [
	"fixable",
	"reboot_required",
	"not_offered",
	"no_fix",
	"unconfirmed",
];

export const packageFixState = (p) => {
	if (Number(p?.fixable) > 0 || (p?.fixable === undefined && p?.fix_version))
		return "fixable";
	if (Number(p?.not_offered) > 0) return "not_offered";
	if (Number(p?.no_fix) > 0) return p?.fix_version ? "not_offered" : "no_fix";
	return Number(p?.unconfirmed) > 0 ? "unconfirmed" : "no_fix";
};
