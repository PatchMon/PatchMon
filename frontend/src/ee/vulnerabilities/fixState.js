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
