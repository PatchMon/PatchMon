import { getGlobalTimezone } from "../../utils/api";
import { FIX_STATES } from "./fixState";

export const STATUS_META = FIX_STATES;

export const SEVERITIES = ["critical", "high", "medium", "low"];

export const SEVERITY_META = {
	critical: {
		label: "Critical",
		hex: "#EF4444",
		badge: "bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-400",
		rank: 4,
	},
	high: {
		label: "High",
		hex: "#f97316",
		badge:
			"bg-orange-100 text-orange-700 dark:bg-orange-900/30 dark:text-orange-400",
		rank: 3,
	},
	medium: {
		label: "Medium",
		hex: "#F59E0B",
		badge:
			"bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-400",
		rank: 2,
	},
	low: {
		label: "Low",
		hex: "#3B82F6",
		badge: "bg-blue-100 text-blue-700 dark:bg-blue-900/30 dark:text-blue-400",
		rank: 1,
	},
	unknown: {
		label: "Unknown",
		hex: "#6B7280",
		badge:
			"bg-secondary-100 text-secondary-700 dark:bg-secondary-700 dark:text-secondary-200",
		rank: 0,
	},
};

export const severityMeta = (severity) =>
	SEVERITY_META[String(severity || "").toLowerCase()] || SEVERITY_META.unknown;

export const severityRank = (severity) => severityMeta(severity).rank;

export const statusMeta = (status) =>
	STATUS_META[status] || {
		label: status || "Unknown",
		badge: "badge-secondary",
	};

export const riskTone = (score) => {
	const s = Number(score) || 0;
	if (s >= 70) return "critical";
	if (s >= 40) return "high";
	if (s >= 15) return "medium";
	if (s > 0) return "low";
	return "none";
};

export const RISK_TONE_META = {
	critical: {
		label: "Critical",
		hex: "#EF4444",
		text: "text-danger-600 dark:text-danger-400",
	},
	high: {
		label: "High",
		hex: "#f97316",
		text: "text-orange-600 dark:text-orange-400",
	},
	medium: {
		label: "Medium",
		hex: "#F59E0B",
		text: "text-warning-600 dark:text-warning-400",
	},
	low: {
		label: "Low",
		hex: "#3B82F6",
		text: "text-primary-600 dark:text-primary-400",
	},
	none: {
		label: "Clear",
		hex: "#10B981",
		text: "text-success-600 dark:text-success-400",
	},
};

export const riskMeta = (score) => RISK_TONE_META[riskTone(score)];

export const heatIntensity = (count, max) => {
	const c = Number(count) || 0;
	const m = Number(max) || 0;
	if (c <= 0 || m <= 0) return 0;
	const ratio = Math.log1p(c) / Math.log1p(Math.max(m, c));
	return Math.round((0.2 + 0.75 * ratio) * 100) / 100;
};

export const hexToRgba = (hex, alpha) => {
	const h = hex.replace("#", "");
	const r = Number.parseInt(h.slice(0, 2), 16);
	const g = Number.parseInt(h.slice(2, 4), 16);
	const b = Number.parseInt(h.slice(4, 6), 16);
	return `rgba(${r}, ${g}, ${b}, ${alpha})`;
};

export const formatEpss = (epss) => {
	if (epss === null || epss === undefined || epss === "") return "-";
	const n = Number(epss);
	if (!Number.isFinite(n)) return "-";
	const pct = n <= 1 ? n * 100 : n;
	if (pct > 0 && pct < 0.1) return "<0.1%";
	return `${pct.toFixed(pct >= 10 ? 0 : 1)}%`;
};

export const formatCvss = (cvss) => {
	if (cvss === null || cvss === undefined || cvss === "") return "-";
	const n = Number(cvss);
	return Number.isFinite(n) ? n.toFixed(1) : "-";
};

export const packageName = (p) =>
	typeof p === "string" ? p : p?.name || p?.package || "";

export const actionPackageNames = (action) => [
	...new Set((action?.packages || []).map(packageName).filter(Boolean)),
];

export const actionHosts = (action) =>
	(action?.hosts || [])
		.map((h) =>
			typeof h === "string"
				? { id: h, hostname: h }
				: {
						id: h?.id ?? h?.host_id,
						hostname: h?.hostname ?? h?.name,
						...(h?.results_from && { results_from: h.results_from }),
					},
		)
		.filter((h) => h.id);

export const canPatchAction = (action) =>
	Boolean(action?.can_patch) &&
	actionPackageNames(action).length > 0 &&
	actionHosts(action).length > 0;

export const isServerRanked = (actions) =>
	(actions || []).some((a) => a?.impact?.new_cves !== undefined);

export const sortActions = (actions) =>
	isServerRanked(actions)
		? [...actions]
		: [...(actions || [])].sort((a, b) => {
				const pa = Number(a.priority) || 4;
				const pb = Number(b.priority) || 4;
				if (pa !== pb) return pa - pb;
				const ka = a.impact?.kev || 0;
				const kb = b.impact?.kev || 0;
				if (ka !== kb) return kb - ka;
				const ca = a.impact?.critical || 0;
				const cb = b.impact?.critical || 0;
				if (ca !== cb) return cb - ca;
				return (b.impact?.cves || 0) - (a.impact?.cves || 0);
			});

export const planImpact = (actions) => {
	const hostIds = new Set();
	const sum = { cves: 0, kernel: 0, kev: 0, critical: 0 };
	const pick = (i, key) => Number(i[`new_${key}`] ?? i[key]) || 0;
	for (const a of actions || []) {
		const i = a.impact || {};
		sum.cves += pick(i, "cves");
		sum.kev += pick(i, "kev");
		sum.critical += pick(i, "critical");
		sum.kernel += Number(i.new_kernel_cves) || 0;
		for (const h of actionHosts(a)) hostIds.add(h.id);
	}
	return { ...sum, hosts: hostIds.size };
};

export const pct = (part, whole) => {
	const p = Number(part) || 0;
	const w = Number(whole) || 0;
	if (w <= 0) return 0;
	return Math.min(100, Math.round((p / w) * 100));
};

export const daysUntil = (iso, now = Date.now()) => {
	if (!iso) return null;
	const t = new Date(iso).getTime();
	if (Number.isNaN(t)) return null;
	return Math.floor((t - now) / 86400000);
};

export const certTone = (days) => {
	if (days === null || days === undefined) return "badge-secondary";
	if (days < 0) return "badge-danger";
	if (days <= 14) return "badge-danger";
	if (days <= 30) return "badge-warning";
	return "badge-success";
};

export const certLabel = (days) => {
	if (days === null || days === undefined) return "Unknown";
	if (days < 0) return `Expired ${Math.abs(days)}d ago`;
	if (days === 0) return "Expires today";
	return `${days}d left`;
};

export const USER_FLAG_LABELS = {
	stale: "Stale",
	never_logged_in: "Never logged in",
	uid0: "Extra UID 0",
	empty_password: "Empty password",
	no_lock: "Shell, no password lock",
	sudo: "Sudo",
};

export const userFlags = (user) => {
	const flags = new Set(user?.flags || []);
	if (user?.password === "empty") flags.add("empty_password");
	if (Number(user?.uid) === 0 && user?.name !== "root") flags.add("uid0");
	return [...flags];
};

export const RISKY_USER_FLAGS = new Set(["uid0", "empty_password", "no_lock"]);

export const sortListening = (rows) =>
	[...(rows || [])].sort((a, b) => {
		const sa = (a.public ? 2 : 0) + (a.vulnerable ? 1 : 0);
		const sb = (b.public ? 2 : 0) + (b.vulnerable ? 1 : 0);
		if (sa !== sb) return sb - sa;
		return (Number(a.port) || 0) - (Number(b.port) || 0);
	});

export const exposureLevel = (row) => {
	if (row?.public && row?.vulnerable) return "exposed_vulnerable";
	if (row?.public) return "exposed";
	if (row?.vulnerable) return "vulnerable";
	return "local";
};

export const scanStatusBadge = (status) => {
	switch (status) {
		case "completed":
		case "complete":
		case "success":
			return { label: "Completed", badge: "badge-success" };
		case "running":
		case "matching":
			return { label: "Running", badge: "badge-primary" };
		case "queued":
		case "pending":
			return { label: "Queued", badge: "badge-secondary" };
		case "partial":
			return { label: "Partial", badge: "badge-warning" };
		case "superseded":
			return { label: "Superseded", badge: "badge-secondary" };
		case "failed":
		case "error":
			return { label: "Failed", badge: "badge-danger" };
		default:
			return { label: status || "Unknown", badge: "badge-secondary" };
	}
};

export const isScanActive = (scan) =>
	["queued", "pending", "running", "matching"].includes(scan?.status);

export const nvdUrl = (cveId) =>
	/^CVE-\d{4}-\d+$/i.test(cveId || "")
		? `https://nvd.nist.gov/vuln/detail/${cveId.toUpperCase()}`
		: null;

export const firstSentence = (text) => {
	const t = String(text || "")
		.replace(/\s+/g, " ")
		.trim();
	const m = t.match(/^(.{20,}?[.!?])\s/);
	return m ? m[1] : t;
};

const longDate = (value, options) =>
	new Date(value).toLocaleDateString("en-GB", {
		day: "numeric",
		month: "long",
		timeZone: getGlobalTimezone() ?? undefined,
		...options,
	});

// dateText names the year only when it is not the current one.
const dateText = (value) => {
	const yearOf = (d) =>
		new Date(d).toLocaleDateString("en-GB", {
			year: "numeric",
			timeZone: getGlobalTimezone() ?? undefined,
		});
	return longDate(value, {
		year: yearOf(value) === yearOf(Date.now()) ? undefined : "numeric",
	});
};

const limitResetSentence = (resetsAt) =>
	new Date(resetsAt ?? Number.NaN) > new Date()
		? `New results start again on ${longDate(resetsAt, { year: "numeric", timeZone: "UTC" })}.`
		: null;

const resultsFromSentence = (at) => {
	const d = new Date(at ?? Number.NaN);
	if (Number.isNaN(d.getTime())) return null;
	return `The results below are from ${dateText(d)}.`;
};

export const cveLimitText = (limit, { resultsFrom } = {}) =>
	[
		limit?.incomplete
			? "Monthly CVE limit reached, so CVEs can be missing here."
			: "Monthly CVE limit reached.",
		limitResetSentence(limit?.resets_at),
		limit?.incomplete ? null : resultsFromSentence(resultsFrom),
	]
		.filter(Boolean)
		.join(" ");

export const systemName = (os) =>
	String(os || "")
		.replace(/\s*GNU\/Linux/i, "")
		.replace(/\s*\([^)]*\)/g, "")
		.trim() || "this system";

const packagesOf = (n, total) => {
	const all = Number(total) || 0;
	const count = (Number(n) || 0).toLocaleString("en-GB");
	return all > 0
		? `${count} of ${all.toLocaleString("en-GB")} packages`
		: `${count} packages`;
};

const PROBLEM_TEXT = {
	unreachable: () => ({
		text: "PatchMon could not reach the CVE service.",
		scan: "Scan again in a few minutes. If it keeps happening, whoever runs this PatchMon server should check that it can reach the CVE service.",
	}),
	no_data: (scan, system, provider) => ({
		text: `The CVE service has no data for ${system}, so ${packagesOf(scan.items_no_data, scan.items_total)} on this host could not be checked.`,
		scan: "Scanning again does not change that.",
		next: `Ask ${provider ? "your provider" : "PatchMon support"} about ${system}.`,
	}),
	unrecognised: (scan) => ({
		text: `The CVE service did not recognise ${packagesOf(scan.items_unrecognised, scan.items_total)} on this host, so their CVEs are not listed here.`,
		scan: "Scanning again does not change that: check these packages with their vendor.",
	}),
	unanswered: (scan) => ({
		text: `The CVE service gave no answer for ${packagesOf(scan.items_unanswered, scan.items_total)} on this host, so CVEs can be missing here.`,
		scan: "Scan again.",
	}),
	licence: (_scan, _system, provider) => ({
		text: "The CVE service did not accept the licence of this PatchMon server.",
		scan: provider
			? "Ask your provider to check it, then scan again."
			: "Check it under Settings, Licence, then scan again.",
	}),
	no_access: (_scan, _system, provider) => ({
		text: "This PatchMon server has no access to the CVE service. It needs an online licence with CVE scanning, or an API key for the CVE service.",
		scan: provider
			? "Ask your provider about it."
			: "Set that up, then scan again.",
	}),
	interrupted: () => ({
		text: "The scan was interrupted.",
		scan: "Scan again.",
	}),
	error: () => ({
		text: "PatchMon could not finish the scan.",
		scan: "Scan again. If it keeps happening, the server log names the cause.",
	}),
};

export const scanProblemText = (
	scan,
	{ os, provider = false, canScan = true } = {},
) => {
	const problem = PROBLEM_TEXT[scan?.reason]?.(scan, systemName(os), provider);
	if (!problem) return null;
	const other = provider
		? "Ask your provider if it stays like this."
		: "The host is scanned again with its agent's next inventory.";
	const next = canScan ? [problem.scan, problem.next] : [problem.next ?? other];
	return [problem.text, ...next].filter(Boolean).join(" ");
};

export const foundNothingKnown = (scan) =>
	!Number(scan?.cves_found) &&
	(scan?.status === "failed" ||
		["no_data", "unanswered"].includes(scan?.reason) ||
		2 * (Number(scan?.items_unanswered) || 0) >
			(Number(scan?.items_total) || 0));

const SHOWN_CUT_LISTS = 3;

const limitText = (...causes) =>
	`This is a lower limit: ${causes.filter(Boolean).join(", or ")}.`;

const CUT = "the CVE service does not list every CVE of some packages";
const PARTLY = "a scan could not check everything";

export const LOWER_LIMIT_TEXT = limitText(
	CUT,
	"a package has another version since its last scan",
	PARTLY,
);

// movedText says which packages nobody has asked the CVE service about in the version that the host has now.
export const movedText = (host) => {
	const moved = host?.cut_moved ?? [];
	if (moved.length === 0) return null;
	const names = moved.filter((m) => !m.kernel).map((m) => m.package);
	const shown = names.slice(0, SHOWN_CUT_LISTS);
	if (names.length > shown.length)
		shown.push(
			`${atLeast(names.length - shown.length)} more ${names.length - shown.length === 1 ? "package" : "packages"}`,
		);
	return [
		moved.some((m) => m.kernel) &&
			"The host runs another kernel since the last scan, so more CVEs can apply.",
		names.length > 0 &&
			`${new Intl.ListFormat("en-GB").format(shown)} ${names.length === 1 ? "has" : "have"} another version since the last scan, so more CVEs can apply.`,
	]
		.filter(Boolean)
		.join(" ");
};

export const LISTED_SCORE_TEXT =
	"The score counts only the listed CVEs, so the risk can be higher.";

export const hostLimitText = (host) => {
	if (!host?.counts_incomplete) return null;
	const moved = host.cut_moved ?? [];
	const cut = Number(host.items_cut) > moved.length;
	const why =
		(cut || host.results_incomplete || moved.length === 0) &&
		limitText(
			(cut || !host.results_incomplete) && CUT,
			host.results_incomplete && PARTLY,
		);
	return [why, movedText(host)].filter(Boolean).join(" ");
};

const namedCuts = (host) => [
	...(host.cut_lists ?? []),
	...(host.cut_moved ?? []),
];

// packageMayLack is whether the CVEs of one package on a host can be more than are listed.
export const packageMayLack = (host, name) =>
	Boolean(host?.counts_incomplete) &&
	(Boolean(host.results_incomplete) ||
		Number(host.items_cut) > namedCuts(host).length ||
		namedCuts(host).some((l) => l.package === name));

// atLeast marks a count that leaves out CVEs the service did not name.
export const atLeast = (n, incomplete) =>
	`${(Number(n) || 0).toLocaleString("en-GB")}${incomplete ? "+" : ""}`;

export const serviceTotalText = ({ package: name, listed, total }) => {
	const shown = Number(listed) || 0;
	const are = shown === 1 ? "is" : "are";
	return Number(total) > 0
		? `${name} has ${atLeast(total)} CVEs, ${atLeast(shown)} ${are} listed.`
		: `${name} has more CVEs than the ${atLeast(shown)} that ${are} listed.`;
};

// nothingFoundText stands where there is nothing to do, but more CVEs can apply.
export const nothingFoundText = (host) => {
	const moved = host?.cut_moved ?? [];
	if (moved.length === 0)
		return "Nothing found so far, but more CVEs can apply.";
	return `Nothing found so far. Scan again to check the new ${moved.every((m) => m.kernel) ? "kernel" : "version"}.`;
};

export const packageLimitText = (p) => {
	if (!p?.counts_incomplete) return null;
	if (Number(p.service_total) > 0)
		return `The CVE service knows ${atLeast(p.service_total)} CVEs for ${p.name} and does not list them all. The counts are a lower limit.`;
	if (p.version_changed)
		return `${p.name} has another version on a host since its last scan, so more CVEs can apply. The counts are a lower limit.`;
	return `The CVE service does not list all CVEs of ${p.name}. The counts are a lower limit.`;
};

export const listCutText = (scan) => {
	const lists = scan?.cut_lists ?? [];
	const n = Math.max(Number(scan?.items_cut) || 0, lists.length);
	if (n === 0) return null;
	const shown = lists.slice(0, SHOWN_CUT_LISTS);
	const rest = n - shown.length;
	const others =
		rest > 0 &&
		`${atLeast(rest)} ${shown.length > 0 ? "more " : ""}${rest === 1 ? "package has" : "packages have"} more CVEs than the CVE service lists.`;
	return [
		...shown.map(serviceTotalText),
		others,
		"The counts are a lower limit.",
	]
		.filter(Boolean)
		.join(" ");
};

// cutListsNow counts what a host still lists of each cut list: a package report can close CVEs before the next scan.
export const cutListsNow = (host, vulns) => ({
	cut_lists: (host?.cut_lists ?? []).map((l) => ({
		...l,
		listed: new Set(
			vulns.filter((v) => v.package === l.package).map((v) => v.cve_id),
		).size,
	})),
	items_cut: (Number(host?.items_cut) || 0) - (host?.cut_moved?.length ?? 0),
});

export const missingSourcesText = (scan) => {
	const names = scan?.missing_sources ?? [];
	return names.length === 0
		? null
		: `The CVE service does not have ${names.length === 1 ? "this source" : "these sources"}: ${new Intl.ListFormat("en-GB").format(names)}. CVEs that only ${names.length === 1 ? "it lists" : "they list"} can be missing.`;
};

// resultsFromText marks a host, or a row of a list, whose results come from an earlier scan.
export const resultsFromText = (row) => {
	if (!row?.results_from) return null;
	const from = dateText(row.results_from);
	const earlier = Number(row.hosts_from_earlier_scan) || 0;
	const all =
		row.host_count ?? (Array.isArray(row.hosts) ? row.hosts.length : row.hosts);
	if (earlier > 0 && Number(all) > earlier)
		return `On ${earlier.toLocaleString("en-GB")} of ${Number(all).toLocaleString("en-GB")} hosts from an earlier scan, the oldest of ${from}`;
	return `From the scan of ${from}`;
};

export const notCheckedText = (host) =>
	host?.not_checked_since
		? `Not checked since ${dateText(host.not_checked_since)}`
		: "Not checked yet";

export const INCOMPLETE_LABEL = "Last scan incomplete";

export const incompleteLabel = (host) =>
	host?.not_checked_since ? notCheckedText(host) : INCOMPLETE_LABEL;

export const showsIncomplete = (host) =>
	Boolean(host?.last_scan_incomplete) &&
	host.scanned !== false &&
	!host.not_checked;

export const unsupportedText = (os) => {
	const name = ["Windows", "FreeBSD"].find((n) =>
		String(os || "")
			.toLowerCase()
			.includes(n.toLowerCase()),
	);
	return `CVE scanning is not supported on ${name ?? "this system"}.`;
};

export const noCoverageText = (os) =>
	`The CVE service has no data for ${systemName(os)}. A scan can show open ports and other findings, but not the CVEs of this system's packages.`;

export const scanErrorText = (scan, options) =>
	[
		scan?.reason === "cve_limit"
			? cveLimitText({
					resets_at: scan.resets_at,
					incomplete: scan.status === "partial",
				})
			: scanProblemText(scan, { os: scan?.os, ...options }),
		scan?.error,
		listCutText(scan),
		missingSourcesText(scan),
	]
		.filter(Boolean)
		.join(" ");

export const lastScanText = (scan, options) => {
	if (scan?.status === "failed") {
		if (scan.reason === "cve_limit") return null;
		return ["The last scan did not finish.", scanProblemText(scan, options)]
			.filter(Boolean)
			.join(" ");
	}
	if (scan?.status !== "partial") return null;
	const problem = scanProblemText(scan, options);
	const rest = scan.error
		? `The last scan is incomplete: ${scan.error}.`
		: null;
	const kept = scan.results_kept ? "The earlier results stay." : null;
	if (problem) return [problem, kept, rest].filter(Boolean).join(" ");
	if (scan.reason === "cve_limit") return rest;
	return rest ?? "The last scan is incomplete.";
};

export const noVersionText = (unversioned) => {
	const count = Number(unversioned?.count) || 0;
	if (count === 0) return null;
	const names = unversioned.names ?? [];
	const more = count - names.length;
	const listed = more > 0 ? [...names, `${more} more`] : names;
	const one = count === 1;
	return `${count.toLocaleString("en-GB")} ${one ? "program reports" : "programs report"} no version, so CVEs in ${one ? "its" : "their"} own code could not be checked: ${new Intl.ListFormat("en-GB").format(listed)}.`;
};
