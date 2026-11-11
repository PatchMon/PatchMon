import { licenseErrorText } from "./license";

export const TRIAL_WARNING_DAYS = 7;

export const daysText = (n) => `${n} ${n === 1 ? "day" : "days"}`;

export const formatLicenceDate = (value) => {
	if (!value) return null;
	const d = new Date(value);
	if (Number.isNaN(d.getTime())) return null;
	return d.toLocaleDateString(undefined, {
		day: "numeric",
		month: "short",
		year: "numeric",
	});
};

export const trialDaysLeft = (status) =>
	status?.days_left?.term ?? status?.days_left?.document ?? null;

export const statusBadge = (status) => {
	if (!status) return null;
	if (status.trial && (status.state === "active" || status.state === "grace")) {
		const left = trialDaysLeft(status);
		return {
			label: left == null ? "Trial" : `Trial, ${daysText(left)} left`,
			className:
				left != null && left <= TRIAL_WARNING_DAYS
					? "badge-warning"
					: "badge-primary",
		};
	}
	switch (status.state) {
		case "active":
			return { label: "Active", className: "badge-success" };
		case "grace":
			return { label: "Grace period", className: "badge-warning" };
		case "read_only":
			return { label: "Read-only", className: "badge-danger" };
		case "invalid":
			return { label: "Not valid", className: "badge-danger" };
		default:
			return { label: "Community", className: "badge-secondary" };
	}
};

export const invalidReasonText = (reason) =>
	licenseErrorText(reason) ?? "The stored licence could not be verified.";

export const statusSummary = (status) => {
	const licence = status?.licence;
	switch (status?.state) {
		case "unlicensed":
			return "Every core feature is free. A licence adds PRO modules.";
		case "grace": {
			const expired = formatLicenceDate(licence?.expires);
			const graceEnds = formatLicenceDate(licence?.grace_ends);
			if (expired && graceEnds) {
				return `Your licence expired on ${expired}. PRO modules keep working until ${graceEnds}.`;
			}
			return "Your licence has expired. PRO modules keep working during the grace period.";
		}
		case "read_only":
			return "PRO modules are read-only. Nothing has been deleted. Core features are unaffected.";
		case "invalid":
			return invalidReasonText(status.reason);
		default:
			return null;
	}
};

export const FLAG_TEXT = {
	clock_rollback:
		"This server's clock has gone backwards. PRO modules are read-only until the clock is correct.",
	bound_elsewhere: "This licence is now in use on another server.",
	upgrade_required:
		"This licence needs a newer version of PatchMon. Update PatchMon to use it.",
	refresh_failing: "The last attempts to renew this licence online failed.",
};

export const overLimitModeText = (mode) => {
	if (mode === "block") return "When over a limit: block new hosts";
	if (mode === "warn") return "When over a limit: warn and keep enrolling";
	return null;
};

export const usageText = (used, limit) =>
	limit == null ? `${used ?? 0}` : `${used ?? 0} / ${limit}`;

export const moduleStateBadge = (state) => {
	if (state === "active") return { label: "On", className: "badge-success" };
	if (state === "read_only")
		return { label: "Read-only", className: "badge-warning" };
	return { label: "Locked", className: "badge-secondary" };
};

const SOURCE_TEXT = {
	core: "Included",
	plan: "Included in your plan",
	licence: "Licence",
};

export const moduleSourceText = (module) => {
	const from = (module?.from ?? []).map((f) => SOURCE_TEXT[f] ?? f);
	if (from.length > 0) return from.join(", ");
	return module?.state === "absent" ? "Needs a licence" : "";
};

export const sourceLabel = (source, mode) => {
	if (source === "env_file") return "File from environment";
	if (source === "provisioned") return "PatchMon Cloud";
	if (mode === "online" || source === "online") return "Online";
	if (mode === "offline" || source === "file") return "Offline";
	return null;
};

export const poolUsageText = (pool) => {
	if (pool.used == null) return "No usage reported yet";
	const of = pool.included != null ? ` of ${pool.included}` : "";
	const reset = pool.reset_at
		? `, resets ${formatLicenceDate(pool.reset_at)}`
		: "";
	return `${pool.used}${of} used${reset}`;
};
