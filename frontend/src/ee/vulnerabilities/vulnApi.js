import api, { getGlobalTimezone } from "../../utils/api";
import { withFixState } from "./fixState";

const BASE = "/vulnerabilities";
const NAMES_PER_REQUEST = 40;

export const asItems = (data) => {
	if (Array.isArray(data)) return data;
	if (Array.isArray(data?.items)) return data.items;
	return [];
};

const clean = (params = {}) =>
	Object.fromEntries(
		Object.entries(params).filter(
			([, v]) => v !== undefined && v !== null && v !== "" && v !== "all",
		),
	);

export const normaliseCveRow = (row) => ({
	...withFixState(row),
	hosts_count: row?.hosts_count ?? row?.host_count ?? row?.hosts?.length ?? 0,
});

export const normaliseCveDetail = (data) => {
	const cve = data?.cve || {};
	return {
		...data,
		cve: { ...cve, full: cve.full ?? cve.full_doc ?? null },
		affected: (data?.affected || []).map(withFixState),
	};
};

export const normaliseHostRow = (row) => ({
	...row,
	exposed:
		typeof row?.exposed === "boolean"
			? row.exposed
			: Number(row?.exposed ?? row?.exposed_ports) > 0,
});

const findingRef = (f) => f?.ref ?? f?.data?.name ?? f?.data?.path ?? null;

export const normaliseHostView = (data) => {
	if (!data) return data;
	const vulns = (data.vulnerabilities || []).map(withFixState);
	const findings = data.findings || [];
	const cvesByPackage = new Map();
	for (const v of vulns) {
		for (const name of [v.package, v.source_package]) {
			if (!name) continue;
			cvesByPackage.set(
				name,
				(cvesByPackage.get(name) || new Set()).add(v.cve_id),
			);
		}
	}
	const titlesFor = (kind, ref) =>
		findings
			.filter(
				(f) =>
					f.kind === kind &&
					ref &&
					(findingRef(f) === ref ||
						String(findingRef(f) || "").split(":")[0] === ref),
			)
			.map((f) => f.title)
			.filter(Boolean);
	return {
		...data,
		vulnerabilities: vulns,
		host: normaliseHostRow(data.host || {}),
		listening: (data.listening || []).map((l) => {
			const cves = l.package ? cvesByPackage.get(l.package)?.size || 0 : 0;
			return {
				...l,
				vulnerable: l.vulnerable ?? cves > 0,
				cves: l.cves ?? cves,
			};
		}),
		users: (data.users || []).map((u) => ({
			...u,
			finding_titles: titlesFor("user", u.name),
		})),
		unmanaged: (data.unmanaged || []).map((u) => ({
			...u,
			cves:
				u.cves ??
				findings.find((f) => f.kind === "unmanaged" && findingRef(f) === u.path)
					?.data?.cves,
			finding_titles: titlesFor("unmanaged", u.path),
		})),
	};
};

export const vulnAPI = {
	getSummary: () => api.get(`${BASE}/summary`).then((res) => res.data),
	getActions: (scope = {}) =>
		api
			.get(`${BASE}/actions`, { params: clean(scope) })
			.then((res) => asItems(res.data)),
	getCves: (params = {}) =>
		api.get(`${BASE}/cves`, { params: clean(params) }).then((res) => ({
			...res.data,
			items: asItems(res.data).map(normaliseCveRow),
		})),
	getCve: (id, { full = false, page, page_size, ...scope } = {}) =>
		api
			.get(`${BASE}/cves/${encodeURIComponent(id)}`, {
				params: clean({
					...scope,
					full: full ? 1 : undefined,
					page,
					page_size,
				}),
			})
			.then((res) => normaliseCveDetail(res.data)),
	getAllAffected: async (id, scope = {}) => {
		const all = [];
		let total;
		for (let page = 1; ; page++) {
			const data = await vulnAPI.getCve(id, {
				...scope,
				page,
				page_size: 500,
			});
			all.push(...data.affected);
			total = data.total ?? all.length;
			if (data.affected.length === 0 || all.length >= total) return all;
		}
	},
	getInstalls: async (names) => {
		const all = [];
		for (let i = 0; i < names.length; i += NAMES_PER_REQUEST) {
			const { data } = await api.get(`${BASE}/installs`, {
				params: { name: names.slice(i, i + NAMES_PER_REQUEST) },
				paramsSerializer: { indexes: null },
			});
			all.push(...asItems(data).map(withFixState));
		}
		return all;
	},
	getPackages: () =>
		api.get(`${BASE}/packages`).then((res) => asItems(res.data)),
	getHosts: () =>
		api
			.get(`${BASE}/hosts`)
			.then((res) => asItems(res.data).map(normaliseHostRow)),
	getHost: (hostId) =>
		api
			.get(`${BASE}/hosts/${encodeURIComponent(hostId)}`)
			.then((res) => normaliseHostView(res.data)),
	getHostScan: (hostId) =>
		api
			.get(`${BASE}/hosts/${encodeURIComponent(hostId)}/scan`)
			.then((res) => res.data),
	getFindings: async (kind) => {
		const all = new Map();
		let after;
		do {
			const { data } = await api.get(`${BASE}/findings`, {
				params: clean({ kind, page_size: 500, after }),
			});
			for (const f of asItems(data)) {
				all.set(JSON.stringify([f.host_id, f.kind, f.ref]), f);
			}
			after = data?.next;
		} while (after);
		return [...all.values()];
	},
	getServerNames: ({ host_id, ref }, page) =>
		api
			.get(`${BASE}/findings/server-names`, { params: { host_id, ref, page } })
			.then((res) => res.data),
	getScans: (params = {}) =>
		api.get(`${BASE}/scans`, { params: clean(params) }).then((res) => res.data),
	scan: (body) => api.post(`${BASE}/scan`, body).then((res) => res.data),
};

export const SCAN_SKIP_REASONS = {
	offline: "agent offline",
	host_limit: "licence host limit reached",
	daily_limit: "daily scan limit reached",
	retry_wait: "scanned a moment ago, try again in a few minutes",
	scan_running: "a scan is already running",
	unsupported_os: "only Linux and macOS hosts are scanned",
	agent_update_required: "Please update agent first",
	policy_off: "CVE scanning is turned off in the host's policy",
	policy_error: "could not check the host's policy, try again",
};

export const skipReasonText = (reason) =>
	SCAN_SKIP_REASONS[reason] || reason || "not available";

export const isLimitReason = (reason) =>
	reason === "host_limit" || reason === "daily_limit";

const plural = (n, one, many) => (n === 1 ? one : many);

export const lastScanSummary = (scan) => {
	const when = whenText(scan?.finished_at);
	if (!when) return null;
	if (
		scan.status === "failed" ||
		(scan.reason && scan.reason !== "unrecognised")
	)
		return `The last scan ended ${when} without a complete result.`;
	const n = Number(scan.cves_found) || 0;
	return `Scanned ${when}, ${scan.items_cut > 0 ? "at least " : ""}${n.toLocaleString("en-GB")} ${plural(n, "CVE", "CVEs")} found.`;
};

const whenText = (at) => {
	const d = new Date(at ?? Number.NaN);
	if (Number.isNaN(d.getTime())) return null;
	const timeZone = getGlobalTimezone() ?? undefined;
	const time = d.toLocaleTimeString("en-GB", {
		hour: "2-digit",
		minute: "2-digit",
		timeZone,
	});
	const dayOf = (value, options) =>
		value.toLocaleDateString("en-GB", { timeZone, ...options });
	return dayOf(d) === dayOf(new Date())
		? `at ${time}`
		: `on ${dayOf(d, { day: "numeric", month: "long" })} at ${time}`;
};

export const limitReasonText = (
	reason,
	limit,
	workspacesOn = false,
	nextScanAt = null,
) => {
	const n = Number.isInteger(limit) ? limit : null;
	if (reason === "host_limit") {
		return n === null
			? workspacesOn
				? "Your licence has no room for more hosts."
				: "Your licence's hosts including Macs are all in use. Add a pack to cover more."
			: `Your licence covers ${n} ${plural(n, "host", "hosts")} including Macs. Add a pack to cover more.`;
	}
	if (reason === "daily_limit") {
		const when = whenText(nextScanAt);
		const next = when
			? `The next scan is possible ${when}.`
			: "The next scan runs tomorrow.";
		return n === null
			? `Your licence's daily CVE scan limit is reached. ${next}`
			: `Your licence allows ${n} CVE ${plural(n, "scan", "scans")} per host a day. ${next}`;
	}
	return skipReasonText(reason);
};

const BLOCK_TEXT = {
	scan_running: "A scan of this host is running.",
	offline:
		"The agent is offline. You can scan this host as soon as it reconnects.",
	agent_update_required: "Update the agent on this host, then scan it.",
	policy_off:
		"CVE scanning is turned off in this host's policy. Turn it on there to scan.",
	policy_error: "PatchMon could not check this host's policy. Try again.",
	unsupported_os: "Only Linux and macOS hosts are scanned.",
};

export const scanBlockText = (block, workspacesOn = false) => {
	if (!block?.reason) return null;
	if (isLimitReason(block.reason)) {
		return limitReasonText(
			block.reason,
			block.limit,
			workspacesOn,
			block.next_scan_at,
		);
	}
	if (block.reason === "retry_wait") {
		const when = whenText(block.next_scan_at) ?? "in a few minutes";
		return `The last scan does not count towards today's limit. A new scan is possible ${when}.`;
	}
	return BLOCK_TEXT[block.reason] ?? `${skipReasonText(block.reason)}.`;
};

const MAX_WAIT_MS = 60 * 60 * 1000;

export const scanPollMs = (state, now = Date.now()) => {
	if (state?.scan_progress) return 5000;
	const block = state?.scan_block;
	if (!block) return false;
	if (block.next_scan_at) {
		const wait = new Date(block.next_scan_at).getTime() - now;
		return Number.isNaN(wait)
			? false
			: Math.min(Math.max(wait + 1000, 5000), MAX_WAIT_MS);
	}
	if (block.reason === "scan_running") return 5000;
	return ["offline", "agent_update_required"].includes(block.reason)
		? 30000
		: false;
};

// What a page waits for while it polls often, or null.
export const scanWaitsFor = (state) => {
	if (state?.scan_progress || state?.scan_block?.reason === "scan_running")
		return "scan";
	const reason = state?.scan_block?.reason;
	return ["offline", "agent_update_required"].includes(reason) ? reason : null;
};

export const VULN_KEY = "vulnerabilities";

export const vulnKeys = {
	all: [VULN_KEY],
	summary: [VULN_KEY, "summary"],
	actions: [VULN_KEY, "actions"],
	scopedActions: (scope) => [VULN_KEY, "actions", scope],
	cves: (params) => [VULN_KEY, "cves", params],
	cve: (id, full, scope = {}) => [
		VULN_KEY,
		"cve",
		id,
		full ? "full" : "stored",
		scope,
	],
	cveMore: (id, scope = {}) => [VULN_KEY, "cve", id, "more", scope],
	installs: (names) => [VULN_KEY, "installs", names],
	packages: [VULN_KEY, "packages"],
	hosts: [VULN_KEY, "hosts"],
	host: (hostId) => [VULN_KEY, "host", hostId],
	hostScan: (hostId) => [VULN_KEY, "host-scan", hostId],
	findings: (kind) => [VULN_KEY, "findings", kind],
	serverNames: (f) => [VULN_KEY, "server-names", f.host_id, f.ref],
	scanPage: (params) => [VULN_KEY, "scans", params],
};

export const invalidateVulnData = (queryClient) =>
	queryClient.invalidateQueries({
		predicate: (q) => q.queryKey[0] === VULN_KEY && q.queryKey[1] !== "cve",
	});

export const invalidateVulnLists = (queryClient) =>
	queryClient.invalidateQueries({
		predicate: (q) =>
			q.queryKey[0] === VULN_KEY && !["cve", "host"].includes(q.queryKey[1]),
	});

export const invalidateVulnResults = (queryClient) =>
	queryClient.invalidateQueries({
		predicate: (q) =>
			q.queryKey[0] === VULN_KEY &&
			!["cve", "host-scan"].includes(q.queryKey[1]),
	});

export const scanResultMessage = (res, body) => {
	const queued = res?.queued?.length ?? (body?.host_ids?.length || 0);
	const skipped = res?.skipped || [];
	const limited = skipped.find((s) => isLimitReason(s?.reason));
	if (!queued && skipped.length) {
		const [only] = skipped;
		const last = skipped.length === 1 ? lastScanSummary(only.last_scan) : null;
		if (last) {
			return {
				level: "warning",
				text: `${last} ${scanBlockText(only)}`,
				licenceLink: Boolean(limited),
				resultsOf: only.host_id,
			};
		}
		if (limited) {
			return {
				level: "warning",
				text: `No scans started. ${limitReasonText(limited.reason, limited.limit, false, limited.next_scan_at)}`,
				licenceLink: true,
			};
		}
		return {
			level: "warning",
			text: `No scans started: ${skipReasonText(skipped[0]?.reason)}.`,
		};
	}
	if (!queued) {
		return {
			level: "warning",
			text: "No hosts were eligible for a scan.",
		};
	}
	const base = `Scan requested for ${queued} ${queued === 1 ? "host" : "hosts"}.`;
	if (limited) {
		return {
			level: "warning",
			text: `${base} ${skipped.length} skipped. ${limitReasonText(limited.reason, limited.limit, false, limited.next_scan_at)}`,
			licenceLink: true,
		};
	}
	return {
		level: skipped.length ? "warning" : "success",
		text: skipped.length
			? `${base} ${skipped.length} skipped (${skipReasonText(skipped[0]?.reason)}).`
			: `${base} Results appear when the agents report back.`,
	};
};

export const scanErrorMessage = (error, workspacesOn = false) => {
	const status = error?.response?.status;
	const msg = error?.response?.data?.error;
	const limit = error?.response?.data?.limit;
	if (status === 429) {
		if (Number.isInteger(limit)) return limitReasonText("daily_limit", limit);
		return (
			error?.response?.data?.message ||
			msg ||
			"Too many requests. Try again later."
		);
	}
	if (status === 402 && error?.response?.data?.limit_key === "pmvas")
		return limitReasonText("host_limit", limit, workspacesOn);
	if (status === 402)
		return (
			msg || "Your licence host limit for vulnerability scanning is reached."
		);
	return msg || error?.message || "Could not start the scan";
};
