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
	unknown: {
		label: "Not known yet",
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
	unknown:
		"PatchMon does not know yet whether the repositories of these hosts offer the fix.",
};

export const fixLabel = (state) =>
	FIX_STATES[state]?.short ?? FIX_STATES[state]?.label ?? null;

export const FIX_FILTER_STATES = [
	"fixable",
	"reboot_required",
	"not_offered",
	"no_fix",
	"unknown",
];

const FROM_SERVER = {
	available: "fixable",
	restart_required: "reboot_required",
	not_in_repositories: "not_offered",
	none: "no_fix",
	unknown: "unknown",
	unconfirmed: "unknown",
};

const isUnconfirmed = (row) => row?.status === "unconfirmed";

export const UNCONFIRMED_TEXT =
	"The distribution lists this package as affected, but has not confirmed it or published a fix. These CVEs are not part of the totals or the risk score.";

export const fixStateOf = (row) =>
	isUnconfirmed(row)
		? "unknown"
		: (FROM_SERVER[row?.fix_state] ?? FROM_SERVER[row?.status] ?? row?.status);

export const withFixState = (row) => ({
	...row,
	status: fixStateOf(row),
	...(isUnconfirmed(row) && { unconfirmed: true }),
});

export const statusQuery = (states) =>
	states
		.flatMap((s) => (s === "unknown" ? ["unknown", "unconfirmed"] : [s]))
		.join(",") || undefined;

const COUNTS = ["fixable", "reboot", "not_offered", "fix_unknown", "no_fix"];

export const onlyUnconfirmed = (p) =>
	Number(p?.unconfirmed) > 0 && !COUNTS.some((key) => Number(p?.[key]) > 0);

export const packageFixState = (p) => {
	const has = (key) => Number(p?.[key]) > 0;
	if (onlyUnconfirmed(p)) return "unknown";
	if (p?.fix_state) return fixStateOf(p);
	if (has("fixable")) return "fixable";
	if (has("reboot")) return "reboot_required";
	if (has("not_offered")) return "not_offered";
	if (has("fix_unknown")) return "unknown";
	return "no_fix";
};
