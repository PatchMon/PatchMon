// Reporting-state derivation shared by the Hosts table, the Reporting filter
// and HostStatusPills. Kept in one module so the pill colours and the filter
// predicate can never drift apart.
//
// Computed purely from `last_update` and the configured agent update_interval.
// Mirrors the legacy effectiveStatus / isStale boundary (x2 of update_interval)
// but adds the intermediate "overdue" amber state between x1 and x2.
//
// The time-based derivation deliberately does NOT depend on `host.status`,
// unlike the SQL `isStale` flag which only flips for `status='active'` — so a
// host that has gone silent for 19 hours reads correctly as stale.
//
// The one exception is a host that has never reported at all, which gets its
// own "awaiting" state — see `hasNeverReported`.

const DEFAULT_UPDATE_INTERVAL_MINUTES = 60;

/**
 * A host that has never sent a report keeps `status = 'pending'`; the first
 * report flips it to 'active'. Its `last_update` column is seeded with the
 * creation timestamp, so a purely time-based derivation would read a host
 * added seconds ago as healthy and "Reporting" when no agent has ever
 * contacted the server.
 *
 * @param {object|null|undefined} host
 * @returns {boolean}
 */
export const hasNeverReported = (host) => host?.status === "pending";

/**
 * @param {string|null|undefined} lastUpdateIso
 * @param {number} updateIntervalMinutes
 * @param {number} [nowMs] injectable clock, for tests
 * @returns {"reporting"|"overdue"|"stale"}
 */
export const deriveReportingStateByTime = (
	lastUpdateIso,
	updateIntervalMinutes,
	nowMs = Date.now(),
) => {
	if (!lastUpdateIso) return "stale";
	const lastUpdateMs = new Date(lastUpdateIso).getTime();
	if (!Number.isFinite(lastUpdateMs)) return "stale";
	const interval = Number.isFinite(updateIntervalMinutes)
		? Math.max(1, updateIntervalMinutes)
		: DEFAULT_UPDATE_INTERVAL_MINUTES;
	const elapsedMin = Math.max(0, (nowMs - lastUpdateMs) / 60000);
	if (elapsedMin <= interval) return "reporting";
	if (elapsedMin <= interval * 2) return "overdue";
	return "stale";
};

/**
 * Cross-couples the time-based state with live WebSocket state.
 *
 * `wsConnectedOrUnknown` should be true when either the agent's WS is
 * known-connected OR the WS status has not loaded yet. This prevents a brief
 * "Stale" flicker on healthy hosts during the wsStatusMap loading window: only
 * an explicit `connected: false` from the API downgrades the pill to red.
 *
 * A host that has never reported returns "awaiting" regardless of elapsed time
 * or WebSocket state: there is no report to be fresh or stale about.
 *
 * @param {object|null|undefined} host
 * @param {boolean} wsConnectedOrUnknown
 * @param {number} updateIntervalMinutes
 * @param {number} [nowMs] injectable clock, for tests
 * @returns {"awaiting"|"reporting"|"overdue"|"stale"}
 */
export const deriveReportingState = (
	host,
	wsConnectedOrUnknown,
	updateIntervalMinutes,
	nowMs = Date.now(),
) => {
	if (hasNeverReported(host)) return "awaiting";
	const timeState = deriveReportingStateByTime(
		host?.last_update,
		updateIntervalMinutes,
		nowMs,
	);
	if (timeState === "reporting") return "reporting";
	return wsConnectedOrUnknown ? "overdue" : "stale";
};

export const hasRejectedReport = (host) => !!host?.report_rejected_at;

export const REPORT_REJECTED_LABEL = "Report rejected";

export const rejectedReportTooltip = (host, formatRelative) => {
	if (!hasRejectedReport(host)) return "";
	const since = formatRelative(host.report_rejected_at);
	const reason =
		{
			report_too_many_packages:
				"it lists more packages than one report can hold",
			report_too_many_entries:
				"one of its lists is longer than a report can hold",
			report_text_too_long: "one of its texts is longer than a report can hold",
		}[host.report_rejected_reason] ?? "it is larger than the server accepts";
	return `The server has refused this host's package report since ${since}, most recently because ${reason}. The agent is still checking in, but its package data is out of date.`;
};

export const isReadOnlyHost = (host) => !!host?.read_only_at;

export const READ_ONLY_LABEL = "Read-only";

export const readOnlyTooltip = (host, formatRelative) => {
	if (!isReadOnlyHost(host)) return "";
	const since = formatRelative(host.read_only_at);
	return `Read-only since ${since}: your plan's host limit is exceeded. PatchMon shows this host's last data but accepts no new reports and runs no patching, scans or commands on it. It returns to service when the limit is raised or older hosts are removed.`;
};

export const HOST_STATUS_TEXT = {
	readOnly: readOnlyTooltip,
	rejected: rejectedReportTooltip,
};
