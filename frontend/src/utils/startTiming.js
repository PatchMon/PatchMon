export const TIMING_REFRESH_MS = 30 * 1000;

export const hasTimingError = (timing) => Boolean(timing?.timing_error);

const sameForEveryRun = (timing) =>
	!timing?.patch_delay_type || timing.patch_delay_type === "immediate";

export const startSetBy = (timing) => {
	if (!timing || hasTimingError(timing) || sameForEveryRun(timing)) return null;
	const source = timing.timing_source;
	if (source?.kind === "host" && !source.policy_id) return "on this host";
	const name = source?.policy_name || timing.policy_name;
	return name ? `by host policy ${name}` : null;
};

export const startText = (
	timing,
	{ immediate, needsApproval, formatTime } = {},
) => {
	if (needsApproval) return "After it is approved";
	if (immediate) return "Immediately";
	if (!timing) return "-";
	if (hasTimingError(timing)) return "No start time set";
	if (timing.patch_delay_type === "immediate" || !timing.run_at_iso)
		return "Immediately";
	return formatTime(timing.run_at_iso);
};
