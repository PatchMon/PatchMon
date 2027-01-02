const count = (n, one, many) =>
	`${n.toLocaleString("en-GB")} ${n === 1 ? one : many}`;

const toInt = (v) => Math.max(0, Math.trunc(Number(v) || 0));

const CVE_SCOPE =
	"This only covers software the scan could match against known CVE records.";

export const vulnCoverage = (totals = {}) => {
	const total = toInt(totals?.hosts_total);
	const scanned = Math.min(toInt(totals?.hosts_scanned), total);
	const notChecked = Math.min(
		toInt(totals?.hosts_not_checked),
		total - scanned,
	);
	return {
		total,
		scanned,
		notChecked,
		unscanned: total - scanned - notChecked,
		unconfirmed: toInt(totals?.unconfirmed),
	};
};

export const checkedHostsPhrase = (scanned, total) => {
	if (total === 0) return "No hosts are enrolled";
	if (scanned === total)
		return total === 1
			? "Checked the only host"
			: `Checked all ${count(total, "host", "hosts")}`;
	return `Checked ${scanned.toLocaleString("en-GB")} of ${count(total, "host", "hosts")}`;
};

export const timeAgo = (at, now = Date.now()) => {
	const t = new Date(at).getTime();
	if (Number.isNaN(t)) return null;
	const minutes = Math.floor(Math.max(0, now - t) / 60000);
	if (minutes < 1) return "just now";
	if (minutes < 60) return `${minutes} min ago`;
	const hours = Math.floor(minutes / 60);
	if (hours < 24) return `${hours} ${hours === 1 ? "hour" : "hours"} ago`;
	const days = Math.floor(hours / 24);
	return `${days} ${days === 1 ? "day" : "days"} ago`;
};

const lastScanSentence = (at, label = "Most recent scan") => {
	const ago = at ? timeAgo(at) : null;
	return ago ? `${label} ${ago}.` : null;
};

const unconfirmedSentence = (n) =>
	n > 0
		? `${count(n, "unconfirmed match is", "unconfirmed matches are")} not counted.`
		: null;

export const vulnCoverageSentence = (
	totals,
	lastScanAt,
	{ scope = "cve" } = {},
) => {
	const { total, scanned, notChecked, unscanned, unconfirmed } =
		vulnCoverage(totals);
	if (total === 0) return "No hosts are enrolled, so nothing has been checked.";
	if (scanned === 0)
		return `None of the ${count(total, "host", "hosts")} has been ${notChecked > 0 ? "checked" : "scanned"} yet, so nothing is known about them.`;
	const parts = [`${checkedHostsPhrase(scanned, total)}.`];
	if (unscanned > 0)
		parts.push(
			`${count(unscanned, "host has", "hosts have")} not been scanned yet, so nothing is known about ${unscanned === 1 ? "it" : "them"}.`,
		);
	if (notChecked > 0)
		parts.push(
			`${count(notChecked, "host is", "hosts are")} not checked yet, so nothing is known about ${notChecked === 1 ? "its" : "their"} CVEs.`,
		);
	parts.push(lastScanSentence(lastScanAt));
	if (scope === "cve") {
		parts.push(CVE_SCOPE);
		parts.push(unconfirmedSentence(unconfirmed));
	}
	return parts.filter(Boolean).join(" ");
};

export const hostVulnCoverageSentence = (host = {}) =>
	[
		lastScanSentence(host?.last_scan_at) ??
			"This host has no completed scan time on record.",
		CVE_SCOPE,
		unconfirmedSentence(toInt(host?.unconfirmed)),
	]
		.filter(Boolean)
		.join(" ");

export const awaitingDataHosts = (dashboardStats) => {
	const segment = (dashboardStats?.charts?.updateStatusDistribution || []).find(
		(s) => s?.filter === "awaitingData",
	);
	return toInt(segment?.count);
};

export const securityUpdatesCoverage = (dashboardStats) => {
	const awaiting = awaitingDataHosts(dashboardStats);
	const total = toInt(dashboardStats?.cards?.totalHosts);
	if (awaiting === 0 || total === 0) return null;
	const reported = Math.max(0, total - awaiting);
	return {
		suffix: `${awaiting.toLocaleString("en-GB")} not reported`,
		sentence: `Counted on ${reported.toLocaleString("en-GB")} of ${count(total, "host", "hosts")}. ${count(awaiting, "host has", "hosts have")} not reported ${awaiting === 1 ? "its" : "their"} packages yet, so ${awaiting === 1 ? "its" : "their"} updates are unknown.`,
	};
};

export const latestCompletedAt = (scans = []) =>
	(scans || []).reduce((latest, s) => {
		if (s?.status !== "completed" || !s?.completed_at) return latest;
		const t = new Date(s.completed_at).getTime();
		if (Number.isNaN(t)) return latest;
		return latest === null || t > latest ? t : latest;
	}, null);

export const complianceCoverageSentence = (summary, recentScans) => {
	if (!summary) return null;
	const scanned = toInt(summary.total_hosts);
	const unscanned = toInt(summary.unscanned);
	const neverScanned =
		unscanned > 0
			? `${count(unscanned, "host has", "hosts have")} never been scanned, so ${unscanned === 1 ? "its" : "their"} compliance is unknown.`
			: null;
	if (scanned === 0)
		return ["No host has a completed compliance scan yet.", neverScanned]
			.filter(Boolean)
			.join(" ");
	const latest = latestCompletedAt(recentScans);
	return [
		`Results cover ${scanned === 1 ? "1 scanned host" : `${scanned.toLocaleString("en-GB")} scanned hosts`}.`,
		neverScanned,
		latest !== null
			? lastScanSentence(
					new Date(latest).toISOString(),
					"Most recent completed scan",
				)
			: null,
	]
		.filter(Boolean)
		.join(" ");
};
