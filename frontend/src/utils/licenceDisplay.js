import { formatRelativeTime } from "./api";
import { licenseErrorText } from "./license";

export const TRIAL_WARNING_DAYS = 7;
const CLOUD_TRIAL_NOTICE_DAYS = 3;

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

const REFUSED_LABELS = { suspended: "Suspended", revoked: "Revoked" };

export const refusedRenewal = (status) => {
	const refused = status?.refused_renewal;
	return Object.hasOwn(REFUSED_LABELS, refused?.reason ?? "")
		? { ...refused, label: REFUSED_LABELS[refused.reason] }
		: null;
};

export const refusedRenewalText = ({ features_active, features_end }) => {
	const end = formatLicenceDate(features_end);
	if (features_active) {
		return end
			? `PRO features stay on until ${end}. Core features carry on after that, and nothing is deleted.`
			: "PRO features are still on. Core features carry on, and nothing is deleted.";
	}
	return `PRO features ${end ? `stopped on ${end}` : "have stopped"}. Core features carry on, and nothing has been deleted.`;
};

export const statusBadge = (status) => {
	if (!status) return null;
	const refused = refusedRenewal(status);
	if (refused) return { label: refused.label, className: "badge-danger" };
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

const LABEL_COLOUR_CLASS = {
	amber: "bg-amber-100 text-amber-800 dark:bg-amber-900 dark:text-amber-200",
	blue: "bg-blue-100 text-blue-800 dark:bg-blue-900 dark:text-blue-200",
	green: "bg-green-100 text-green-800 dark:bg-green-900 dark:text-green-200",
	pink: "bg-pink-100 text-pink-800 dark:bg-pink-900 dark:text-pink-200",
	purple:
		"bg-purple-100 text-purple-800 dark:bg-purple-900 dark:text-purple-200",
	red: "bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200",
	teal: "bg-teal-100 text-teal-800 dark:bg-teal-900 dark:text-teal-200",
};

export const licenceLabelClass = (colour) =>
	Object.hasOwn(LABEL_COLOUR_CLASS, colour ?? "")
		? `badge whitespace-nowrap ${LABEL_COLOUR_CLASS[colour]}`
		: "badge-secondary whitespace-nowrap";

export const invalidReasonText = (reason) =>
	licenseErrorText(reason) ?? "The stored licence could not be verified.";

export const isInactiveState = (state) =>
	state === "read_only" || state === "invalid";

export const isUsableState = (state) => state === "active" || state === "grace";

export const isRunningTrial = (status) =>
	status?.trial === true &&
	status.managed !== true &&
	isUsableState(status.state);

// The server sends a missing term end as year 1.
export const termEndTime = (licence) => {
	const end = Date.parse(licence?.term_end);
	return end > 0 ? end : null;
};

export const licenceDates = (status) => {
	const licence = status?.licence;
	const lines = [];
	const end = termEndTime(licence);
	if (end !== null && licence.plan !== "community" && !status.provided_by) {
		const date = formatLicenceDate(end);
		const left = status.days_left?.term;
		lines.push(
			end <= Date.now()
				? `Licence term ended ${date}`
				: `Licence term ends ${date}${left == null ? "" : ` (${daysText(left)} left)`}`,
		);
	}
	const copyEnd = Date.parse(licence?.expires);
	if (copyEnd > 0 && status.state !== "invalid") {
		const online = licence.mode === "online";
		const date = formatLicenceDate(copyEnd);
		const checked =
			online && status.online?.last_ok
				? ` Last checked ${formatRelativeTime(status.online.last_ok)}.`
				: "";
		const text =
			copyEnd <= Date.now()
				? `This copy was valid until ${date}.`
				: `This copy is valid until ${date}${online && !refusedRenewal(status) ? " and renews daily" : ""}.`;
		lines.push(`${text}${checked}`);
	}
	return lines;
};

const termEnded = (licence) => {
	const end = termEndTime(licence);
	return end !== null && end <= Date.now();
};

const DAY_MS = 24 * 60 * 60 * 1000;

const carriesOn = (macs) =>
	macs
		? "Patching your other hosts carries on, with no limit on hosts"
		: "Patching carries on, with no limit on hosts";

const trialEndText = (status, end) => {
	const { expires, grace_ends } = status.licence;
	const grace = Math.max(
		0,
		Math.round((Date.parse(grace_ends) - Date.parse(expires)) / DAY_MS) || 0,
	);
	const active = (key) =>
		status.modules?.some((m) => m.key === key && m.state === "active");
	const lost = [
		...(active("pmvas") ? ["CVE scanning"] : []),
		...(active("macos") ? ["patching Macs", "adding Macs"] : []),
	];
	const named = lost.length
		? `: ${new Intl.ListFormat("en-GB").format(lost)}`
		: "";
	const stops = grace
		? `PRO features stop on ${formatLicenceDate(end + grace * DAY_MS)}, after a grace period`
		: "PRO features stop then";
	return `Your PRO trial ends on ${formatLicenceDate(end)}. ${stops}${named}. ${carriesOn(active("macos"))}, and nothing is deleted. Buy PRO to keep PRO features, or register this server for free in the portal after the trial to cover 25 hosts.`;
};

export const showsCloudNotice = (status, notice) => {
	if (notice?.code !== "term_ending") return true;
	if (refusedRenewal(status)) return false;
	if (!status.trial) return true;
	const left = trialDaysLeft(status);
	return (
		left !== null &&
		left <= CLOUD_TRIAL_NOTICE_DAYS &&
		!termEnded(status.licence)
	);
};

export const noticeText = (status, notice) => {
	if (notice?.code !== "term_ending") return notice?.message;
	if (refusedRenewal(status)) return null;
	if (!isUsableState(status.state) || status.licence?.plan === "community") {
		return null;
	}
	const end = termEndTime(status.licence);
	if (end === null) return notice.message;
	if (end <= Date.now()) return null;
	return status.trial
		? trialEndText(status, end)
		: `Your licence term ends on ${formatLicenceDate(end)}. Paying the renewal in the portal extends it.`;
};

export const OFFLINE_WARNING_DAYS = 30;

export const offlineDaysLeft = (status) => {
	const left = status?.days_left?.document;
	return status?.state === "active" &&
		status.licence?.mode === "offline" &&
		Number.isInteger(left) &&
		left <= OFFLINE_WARNING_DAYS
		? left
		: null;
};

export const offlineEndingText = (status) => {
	const end = Date.parse(status?.licence?.expires);
	if (!(end > 0)) return null;
	if (status.trial) {
		return offlineDaysLeft(status) === null ? null : trialEndText(status, end);
	}
	const termEnd = termEndTime(status.licence);
	const request =
		"choose Apply licence, then Offline file, and follow the steps there.";
	const ended =
		status.licence.mode === "offline" &&
		(status.state === "grace" ||
			(status.state === "read_only" && end <= Date.now()));
	const shortFile =
		!ended &&
		end - Date.parse(status.licence.not_before) <= OFFLINE_WARNING_DAYS * DAY_MS
			? "If this is the first file after an order, wait for our email that you can request the file for the rest of your term. "
			: "";
	const ask =
		termEnd !== null && termEnd - end <= OFFLINE_WARNING_DAYS * DAY_MS
			? `The licence term in it ${termEnd > Date.now() ? "ends" : "ended"} on ${formatLicenceDate(termEnd)}. If you have not renewed the licence yet, renew it first. Then ask us for a new file: ${request} A file made before the renewal cannot run past that date.`
			: `It does not renew by itself. ${shortFile}To get a new one, ${request}`;
	if (ended) {
		return `Your offline licence file ended on ${formatLicenceDate(end)}. ${ask}`;
	}
	return offlineDaysLeft(status) === null
		? null
		: `Your offline licence file ends on ${formatLicenceDate(end)}. ${ask}`;
};

export const offlineCveNeed = (status) => {
	const scanning =
		status?.licence?.mode === "offline" &&
		isUsableState(status.state) &&
		status.modules?.some((m) => m.key === "pmvas" && m.state === "active");
	if (!scanning) return null;
	if (!status.cveapi_key_set) {
		return {
			text: "With an offline licence, CVE scanning also needs an API key for the CVE service. Until your server operator sets CVEAPI_API_KEY, CVE scans fail and find nothing.",
			short: "Also needs an API key for the CVE service",
		};
	}
	if (!status.cveapi_url_set) {
		return {
			text: "If this server has no internet access, CVE scanning also needs CVEAPI_URL set to a CVE service it can reach.",
			short: "Without internet access, also needs CVEAPI_URL set",
		};
	}
	return null;
};

export const lapsedLicence = (status) => {
	const plan = status?.licence?.plan;
	if (
		status?.state !== "read_only" ||
		status.managed === true ||
		status.flags?.includes("clock_rollback") ||
		!termEnded(status.licence)
	) {
		return null;
	}
	if (status.trial === true) return "trial";
	return plan && plan !== "community" && status.licence.licence_id
		? "paid"
		: null;
};

export const statusSummary = (status) => {
	const licence = status?.licence;
	if (refusedRenewal(status) && status.state !== "invalid") return null;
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
			if (lapsedLicence(status) === "trial") {
				const macs = status.modules?.some(
					(m) => m.key === "macos" && m.state === "read_only",
				);
				return `Your PRO trial has ended and PRO features have stopped. ${carriesOn(macs)}, and nothing has been deleted.`;
			}
			return "PRO modules are read-only. Nothing has been deleted. Core features are unaffected.";
		case "invalid":
			return invalidReasonText(status.reason);
		default:
			return null;
	}
};

const FLAG_TEXT = {
	clock_rollback:
		"This server's clock has gone backwards. PRO modules are read-only until the clock is correct. If it is correct now, a new or renewed licence turns them back on.",
	bound_elsewhere: "This licence is now in use on another server.",
	upgrade_required:
		"This licence needs a newer version of PatchMon. Update PatchMon to use it.",
	refresh_failing: "The last attempts to renew this licence online failed.",
};

const REFUSED_FLAG_TEXT = {
	clock_rollback:
		"This server's clock has gone backwards. If it is wrong, correct it: PRO features may be off because of that too.",
	bound_elsewhere: FLAG_TEXT.bound_elsewhere,
	refresh_failing:
		"Checks with the licence service are failing and this licence has not renewed for more than 7 days, so what this page says may be out of date.",
};

const REFRESH_ERROR_TEXT = {
	unreachable:
		"The licence service could not be reached, or did not give a usable answer.",
	rate_limited:
		"The licence service is limiting how often this server can ask. PatchMon tries again by itself.",
	service_unavailable:
		"The licence service is not available at the moment. PatchMon tries again by itself.",
	"licence_inactive:term_ended": "The licence term has ended.",
	"licence_inactive:offline_licence":
		"This licence uses offline files, so it does not renew online.",
	"licence_inactive:suspended": "The licence is suspended.",
	"licence_inactive:revoked": "The licence has been revoked.",
	"licence_inactive:unknown":
		"The licence service says this licence is not active.",
	activation_unknown:
		"The licence service does not recognise this server's activation, so the licence needs to be applied again.",
	"activation token unavailable":
		"This server's stored activation could not be read, so the licence needs to be applied again.",
	refresh_document_rejected:
		"The licence service sent a licence this server could not verify.",
	clock_slow:
		"This server's clock is wrong: it is more than 5 minutes slow. Correct the clock: PatchMon tries again by itself.",
};

const refreshErrorText = (code) =>
	Object.hasOwn(REFRESH_ERROR_TEXT, code ?? "")
		? REFRESH_ERROR_TEXT[code]
		: null;

export const flagNotices = (status) => {
	const flags = status?.flags ?? [];
	const lastError = status?.online?.last_error;
	const refused = Boolean(refusedRenewal(status));
	const text = refused ? REFUSED_FLAG_TEXT : FLAG_TEXT;
	const repeatsRefusal =
		!lastError ||
		lastError.startsWith("licence_inactive:") ||
		flags.includes("bound_elsewhere");
	return flags
		.filter(
			(flag) =>
				text[flag] &&
				!(refused && flag === "refresh_failing" && repeatsRefusal),
		)
		.map((flag) => ({
			flag,
			text: text[flag],
			detail:
				!refused &&
				flag === "refresh_failing" &&
				!(status.managed && lastError === "clock_slow")
					? refreshErrorText(lastError)
					: null,
		}));
};

const SEAT_OVER_TEXT =
	"You are over a licence limit. New hosts are refused until you remove hosts or raise the limit. Hosts above the limit are read-only.";

export const overLimitNotice = (status, limits) => {
	if (status?.seats?.over) return { text: SEAT_OVER_TEXT, licenceLink: false };
	const over = (limits ?? []).filter(
		(l) => l?.over && l.enforced !== false && l.label,
	);
	const labels = over.filter((l) => !l.external).map((l) => l.label);
	const external = over.some((l) => l.external);
	const parts = [];
	if (labels.length > 0) {
		parts.push(
			`You are over a licence limit: ${labels.join(", ")}. Remove hosts that use ${labels.length === 1 ? "it" : "them"}, or raise the limit.`,
		);
	}
	if (external) {
		parts.push(
			"Hosts with CVE scanning or macOS are over your licence's allowance: extra hosts aren't scanned. Add a pack to cover more.",
		);
	}
	if (parts.length === 0) {
		return {
			text: "You are over a licence limit. Remove hosts or raise the limit.",
			licenceLink: false,
		};
	}
	return { text: parts.join(" "), licenceLink: external };
};

export const countText = (n) => Number(n).toLocaleString("en-GB");

const HIDDEN_MODULES = ["msp"];

export const visibleModules = (modules) =>
	(modules ?? []).filter((m) => !HIDDEN_MODULES.includes(m?.key));

export const visibleLimits = (limits) =>
	(limits ?? []).filter(
		(l) => l?.label && (l.flag || l.limit != null || l.used != null),
	);

export const limitValueText = (limit) =>
	limit.used == null && limit.limit != null
		? countText(limit.limit)
		: usageText(limit.used, limit.limit);

export const usageText = (used, limit) =>
	limit == null
		? countText(used ?? 0)
		: `${countText(used ?? 0)} / ${countText(limit)}`;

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

export const COMING_SOON = "Coming soon";

export const flagText = (limit) => {
	if (limit?.coming_soon) return COMING_SOON;
	return (limit?.limit ?? 0) > 0 ? "On" : "Off";
};

const partAsLimit = ({ key, label, used }) => ({
	key: `part-${key}`,
	label,
	used,
});

export const limitTiles = (limits) =>
	limits.flatMap((l) => [l, ...(l.parts ?? []).map(partAsLimit)]);

export const countedTwiceText = (limits) => {
	const shared = limits.find((l) => l.parts?.length > 1);
	const figures = shared
		? shared.parts
		: limits.filter((l) => l.key === "pmvas" || l.key === "macos");
	if (figures.length < 2 || figures.some((l) => !(l.used > 0))) return null;
	return shared
		? "A Mac with CVE scanning is in both figures, but uses one place of the shared allowance."
		: "A Mac with CVE scanning is in both figures.";
};

export const poolIncludedText = (pool) => {
	if (pool.included != null)
		return `${countText(pool.included)} included each month`;
	if (pool.unlimited) return "No monthly limit";
	return null;
};

export const poolUsageText = (pool) => {
	if (pool.used == null) return "No usage reported yet";
	const reset = pool.reset_at
		? `, resets ${formatLicenceDate(pool.reset_at)}`
		: "";
	return `${countText(pool.used)} used${reset}`;
};
