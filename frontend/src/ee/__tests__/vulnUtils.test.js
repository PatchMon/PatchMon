import { describe, expect, it } from "vitest";
import { sortThreatRows } from "../vulnerabilities/ThreatMap";
import {
	asItems,
	lastScanSummary,
	limitReasonText,
	normaliseCveDetail,
	normaliseCveRow,
	normaliseHostRow,
	normaliseHostView,
	scanPollMs,
	scanResultMessage,
	scanWaitsFor,
	skipReasonText,
} from "../vulnerabilities/vulnApi";
import {
	actionHosts,
	actionPackageNames,
	canPatchAction,
	certLabel,
	daysUntil,
	exposureLevel,
	firstSentence,
	formatCvss,
	formatEpss,
	heatIntensity,
	incompleteLabel,
	lastScanText,
	listCutText,
	notCheckedText,
	planImpact,
	resultsFromText,
	riskTone,
	sortActions,
	sortListening,
	systemName,
	unsupportedText,
	userFlags,
} from "../vulnerabilities/vulnUtils";
import { actionsFixture, summaryFixture } from "./fixtures/vulnerabilities";

describe("licence limit messages", () => {
	it("uses the licence's limit value and says what to do next", () => {
		expect(limitReasonText("host_limit", 40)).toBe(
			"Your licence covers 40 hosts including Macs. Add a pack to cover more.",
		);
		expect(limitReasonText("daily_limit", 1)).toBe(
			"Your licence allows 1 CVE scan per host a day. The next scan runs tomorrow.",
		);
		expect(limitReasonText("offline")).toBe("agent offline");
	});
});

describe("why a scan has no complete result", () => {
	const scan = (reason, rest) => ({
		status: "partial",
		reason,
		items_total: 310,
		...rest,
	});
	it.each([
		["Debian GNU/Linux 13 (trixie)", "Debian 13"],
		["Ubuntu 24.04", "Ubuntu 24.04"],
		["", "this system"],
	])("names %s", (os, name) => expect(systemName(os)).toBe(name));

	it.each([
		[
			scan("unrecognised", { items_unrecognised: 12 }),
			/did not recognise 12 of 310 packages/,
		],
		[
			scan("unanswered", { items_unanswered: 200 }),
			/no answer for 200 of 310 packages/,
		],
		[
			{ status: "failed", reason: "licence" },
			/did not finish\. The CVE service did not accept the licence.*Settings, Licence/,
		],
		[
			{ status: "failed", reason: "no_access" },
			/needs an online licence with CVE scanning, or an API key/,
		],
		[
			{ status: "failed", reason: "interrupted" },
			/The scan was interrupted\. Scan again\./,
		],
		[{ status: "failed", reason: "error" }, /the server log names the cause/],
	])("explains %j", (s, text) => expect(lastScanText(s)).toMatch(text));

	it("sends clients to their provider", () => {
		for (const reason of ["no_data", "licence", "no_access"]) {
			const text = lastScanText(scan(reason), { provider: true });
			expect(text).toMatch(/your provider/);
			expect(text).not.toMatch(/Settings|PatchMon support/);
		}
	});

	it("does not tell someone who cannot scan to scan again", () => {
		for (const provider of [true, false]) {
			for (const reason of [
				"unreachable",
				"no_data",
				"unrecognised",
				"unanswered",
				"licence",
				"no_access",
				"interrupted",
				"error",
			]) {
				expect(
					lastScanText(scan(reason), { provider, canScan: false }),
				).not.toMatch(/scan again|scanning again/i);
			}
		}
	});

	it("says that the earlier results stay", () => {
		expect(lastScanText(scan("unanswered", { results_kept: true }))).toMatch(
			/The earlier results stay\./,
		);
	});

	it("says nothing about a complete scan or the monthly limit", () => {
		expect(lastScanText({ status: "completed" })).toBeNull();
		expect(lastScanText({ status: "failed", reason: "cve_limit" })).toBeNull();
	});

	it("loads the host again when a scan becomes possible", () => {
		const now = Date.parse("2026-12-31T12:00:00Z");
		const at = (block) => scanPollMs({ scan_block: block }, now);
		expect(
			at({ reason: "retry_wait", next_scan_at: "2026-12-31T12:10:00Z" }),
		).toBe(601000);
		expect(at({ reason: "scan_running" })).toBe(5000);
		expect(
			at({ reason: "daily_limit", next_scan_at: "2027-01-01T00:00:00Z" }),
		).toBe(3600000);
		expect(scanWaitsFor({ scan_block: { reason: "daily_limit" } })).toBeNull();
		expect(scanWaitsFor({ scan_progress: "running" })).toBe("scan");
		expect(at({ reason: "policy_off" })).toBe(false);
		expect(at(null)).toBe(false);
	});
});

describe("what happened on a host", () => {
	const finished = new Date();
	finished.setHours(0, 1, 0, 0);
	const last_scan = {
		status: "completed",
		finished_at: finished.toISOString(),
		cves_found: 507,
	};

	it("says when it was scanned and what was found", () => {
		expect(lastScanSummary(last_scan)).toBe(
			"Scanned at 00:01, 507 CVEs found.",
		);
		expect(lastScanSummary({ ...last_scan, status: "failed" })).toBe(
			"The last scan ended at 00:01 without a complete result.",
		);
		expect(lastScanSummary(null)).toBeNull();
	});

	it("explains a refused scan and links to its results", () => {
		const message = scanResultMessage(
			{
				queued: [],
				skipped: [
					{
						host_id: "h1",
						reason: "daily_limit",
						limit: 1,
						last_scan,
						next_scan_at: null,
					},
				],
			},
			{ host_ids: ["h1"] },
		);
		expect(message).toEqual({
			level: "warning",
			text: "Scanned at 00:01, 507 CVEs found. Your licence allows 1 CVE scan per host a day. The next scan runs tomorrow.",
			licenceLink: true,
			resultsOf: "h1",
		});
	});

	it("names the scan that results come from", () => {
		const results_from = "2026-12-24T10:00:00Z";
		expect(resultsFromText({ results_from })).toBe(
			"From the scan of 24 December 2026",
		);
		expect(
			resultsFromText({
				results_from,
				hosts_from_earlier_scan: 2,
				host_count: 2,
			}),
		).toBe("From the scan of 24 December 2026");
		expect(
			resultsFromText({ results_from, hosts_from_earlier_scan: 2, hosts: 5 }),
		).toBe(
			"On 2 of 5 hosts from an earlier scan, the oldest of 24 December 2026",
		);
		expect(resultsFromText({ results_from: null })).toBeNull();
		const year = new Date().getFullYear();
		expect(resultsFromText({ results_from: `${year}-02-03T12:00:00Z` })).toBe(
			"From the scan of 3 February",
		);
		expect(notCheckedText({ not_checked_since: results_from })).toBe(
			"Not checked since 24 December 2026",
		);
		expect(notCheckedText({})).toBe("Not checked yet");
		expect(incompleteLabel({ not_checked_since: results_from })).toBe(
			"Not checked since 24 December 2026",
		);
		expect(incompleteLabel({})).toBe("Last scan incomplete");
	});

	it("calls a cut list what it is", () => {
		expect(listCutText({ items_cut: 4 })).toBe(
			"4 packages have more CVEs than the CVE service lists. Their counts are a lower limit.",
		);
		expect(listCutText({ items_cut: 0 })).toBeNull();
	});

	it("names the systems that are not scanned", () => {
		expect(unsupportedText("Microsoft Windows Server 2022")).toMatch(
			/not supported on Windows\./,
		);
		expect(unsupportedText("FreeBSD 14.1")).toMatch(
			/not supported on FreeBSD\./,
		);
	});
});

describe("vulnerability helpers", () => {
	it("ranks actions by priority, then KEV, critical and reach", () => {
		const ranked = sortActions(actionsFixture).map((a) => a.id);
		expect(ranked).toEqual([
			"upgrade_package:openssl",
			"reboot",
			"enable_firewall:inactive",
		]);
		const tie = sortActions([
			{ id: "a", priority: 1, impact: { kev: 0, critical: 5, cves: 9 } },
			{ id: "b", priority: 1, impact: { kev: 1, critical: 0, cves: 1 } },
			{ id: "c", priority: 1, impact: { kev: 0, critical: 5, cves: 20 } },
		]).map((a) => a.id);
		expect(tie).toEqual(["b", "c", "a"]);
	});

	it("sums plan impact and counts distinct hosts", () => {
		expect(planImpact(actionsFixture)).toEqual({
			cves: 26,
			kernel: 0,
			kev: 2,
			critical: 5,
			hosts: 3,
		});
	});

	it("only offers patching when the server says so and there is something to patch", () => {
		const [reboot, openssl, fw] = actionsFixture;
		expect(canPatchAction(openssl)).toBe(true);
		expect(canPatchAction(reboot)).toBe(false);
		expect(canPatchAction(fw)).toBe(false);
		expect(canPatchAction({ ...openssl, packages: [] })).toBe(false);
		expect(actionPackageNames(openssl)).toEqual(["openssl"]);
		expect(actionHosts({ hosts: [{ host_id: "x", name: "n" }, "y"] })).toEqual([
			{ id: "x", hostname: "n" },
			{ id: "y", hostname: "y" },
		]);
	});

	it("formats EPSS as a percentage and CVSS to one decimal", () => {
		expect(formatEpss(0.9731)).toBe("97%");
		expect(formatEpss(0.0523)).toBe("5.2%");
		expect(formatEpss(0.0004)).toBe("<0.1%");
		expect(formatEpss(null)).toBe("-");
		expect(formatCvss(9.8)).toBe("9.8");
		expect(formatCvss(7)).toBe("7.0");
		expect(formatCvss(undefined)).toBe("-");
	});

	it("maps risk scores to tones", () => {
		expect(riskTone(0)).toBe("none");
		expect(riskTone(10)).toBe("low");
		expect(riskTone(15)).toBe("medium");
		expect(riskTone(40)).toBe("high");
		expect(riskTone(88)).toBe("critical");
	});

	it("scales heat intensity on a log curve within bounds", () => {
		expect(heatIntensity(0, 10)).toBe(0);
		expect(heatIntensity(10, 10)).toBe(0.95);
		const mid = heatIntensity(3, 100);
		expect(mid).toBeGreaterThan(0.2);
		expect(mid).toBeLessThan(0.95);
	});

	it("puts exposed and vulnerable listeners first", () => {
		const rows = sortListening([
			{ port: 22, public: true },
			{ port: 8080, public: false, vulnerable: true },
			{ port: 5432, public: true, vulnerable: true },
			{ port: 53 },
		]);
		expect(rows.map((r) => r.port)).toEqual([5432, 22, 8080, 53]);
		expect(exposureLevel(rows[0])).toBe("exposed_vulnerable");
		expect(exposureLevel(rows[3])).toBe("local");
	});

	it("derives risky user flags from the account state", () => {
		expect(
			userFlags({ name: "toor", uid: 0, password: "empty" }).sort(),
		).toEqual(["empty_password", "uid0"]);
		expect(userFlags({ name: "root", uid: 0, flags: ["stale"] })).toEqual([
			"stale",
		]);
	});

	it("labels certificate expiry", () => {
		const now = Date.parse("2026-11-11T00:00:00Z");
		expect(daysUntil("2026-11-21T00:00:00Z", now)).toBe(10);
		expect(certLabel(10)).toBe("10d left");
		expect(certLabel(-3)).toBe("Expired 3d ago");
		expect(certLabel(null)).toBe("Unknown");
	});

	it("sorts the threat map by risk, then KEV", () => {
		const rows = sortThreatRows([
			...summaryFixture.severity_by_host,
			{ host_id: "z", hostname: "zeta", risk: 88, kev: 5 },
		]);
		expect(rows.map((r) => r.host_id)).toEqual(["z", "h-web", "h-db", "h-ci"]);
	});

	it("accepts list responses as a bare array or wrapped in items", () => {
		expect(asItems([1])).toEqual([1]);
		expect(asItems({ items: [2] })).toEqual([2]);
		expect(asItems(null)).toEqual([]);
	});

	it("normalises the backend field names in one place", () => {
		expect(normaliseCveRow({ id: "x", host_count: 4 }).hosts_count).toBe(4);
		expect(
			normaliseCveDetail({ cve: { id: "x", full_doc: { a: 1 } } }).cve.full,
		).toEqual({ a: 1 });
		expect(normaliseCveDetail({ cve: { id: "x" } }).cve.full).toBeNull();
		expect(normaliseHostRow({ exposed: true }).exposed).toBe(true);
		expect(normaliseHostRow({ exposed: false }).exposed).toBe(false);
		expect(normaliseHostRow({ exposed_ports: 2 }).exposed).toBe(true);
		expect(skipReasonText("daily_limit")).toBe("daily scan limit reached");
		expect(skipReasonText("agent_update_required")).toBe(
			"Please update agent first",
		);
		expect(skipReasonText("unsupported_os")).toBe(
			"only Linux and macOS hosts are scanned",
		);
		expect(skipReasonText("policy_off")).toBe(
			"CVE scanning is turned off in the host's policy",
		);
		expect(skipReasonText("policy_error")).toBe(
			"could not check the host's policy, try again",
		);
		expect(skipReasonText("something_new")).toBe("something_new");
	});

	it("marks listening sockets whose package has open CVEs", () => {
		const view = normaliseHostView({
			host: { host_id: "h", exposed: true },
			vulnerabilities: [
				{
					cve_id: "CVE-1",
					package: "openssh-server",
					source_package: "openssh",
				},
				{
					cve_id: "CVE-2",
					package: "openssh-client",
					source_package: "openssh",
				},
			],
			findings: [
				{
					kind: "user",
					ref: "deploy:never_logged_in",
					title: "Never logged in",
				},
			],
			listening: [
				{ port: 22, proto: "tcp", package: "openssh-server", public: true },
				{ port: 53, proto: "udp", package: "systemd-resolved", public: false },
			],
			users: [{ name: "deploy" }, { name: "root" }],
		});
		expect(view.host.exposed).toBe(true);
		expect(view.listening[0]).toMatchObject({ vulnerable: true, cves: 1 });
		expect(view.listening[1]).toMatchObject({ vulnerable: false, cves: 0 });
		expect(view.users[0].finding_titles).toEqual(["Never logged in"]);
		expect(view.users[1].finding_titles).toEqual([]);
	});

	it("keeps the first sentence of a long summary for table rows", () => {
		expect(
			firstSentence(
				"A buffer overflow in the decoder allows code execution.\n\nUsers need to update.",
			),
		).toBe("A buffer overflow in the decoder allows code execution.");
		expect(firstSentence("Short text without a full stop")).toBe(
			"Short text without a full stop",
		);
		expect(firstSentence(null)).toBe("");
	});

	it("keeps server ranking and sums the de-duplicated impact fields", () => {
		const ranked = [
			{
				id: "b",
				priority: 2,
				impact: { cves: 10, new_cves: 10, kev: 1, new_kev: 1 },
			},
			{
				id: "a",
				priority: 1,
				impact: {
					cves: 1608,
					new_cves: 1600,
					kernel_cves: 1598,
					new_kernel_cves: 1598,
					kev: 1,
					new_kev: 0,
					critical: 3,
					new_critical: 2,
				},
			},
			{ id: "c", priority: 1, impact: { cves: 5, new_cves: 0 } },
		];
		expect(sortActions(ranked).map((x) => x.id)).toEqual(["b", "a", "c"]);
		expect(planImpact(ranked)).toMatchObject({
			cves: 1610,
			kernel: 1598,
			kev: 1,
			critical: 2,
		});
	});
});
