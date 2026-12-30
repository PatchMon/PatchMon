import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	complianceCoverageSentence,
	hostVulnCoverageSentence,
	securityUpdatesCoverage,
	vulnCoverageSentence,
} from "../../utils/securityCoverage";

describe("security coverage sentences", () => {
	beforeEach(() => {
		vi.useFakeTimers();
		vi.setSystemTime(new Date("2026-12-03T10:00:00Z"));
	});
	afterEach(() => vi.useRealTimers());

	it("states partial vulnerability coverage, scan age, scope and unconfirmed matches", () => {
		expect(
			vulnCoverageSentence(
				{ hosts_scanned: 38, hosts_total: 40, unconfirmed: 4 },
				"2026-12-03T09:50:00Z",
			),
		).toBe(
			"Checked 38 of 40 hosts. 2 hosts have not been scanned yet, so nothing is known about them. Most recent scan 10 min ago. This only covers software the scan could match against known CVE records. 4 unconfirmed matches are not counted.",
		);
	});

	it("says all hosts were checked only when every host was scanned", () => {
		expect(
			vulnCoverageSentence({ hosts_scanned: 5, hosts_total: 5 }, null, {
				scope: "exposure",
			}),
		).toBe("Checked all 5 hosts.");
		expect(
			vulnCoverageSentence({ hosts_scanned: 1, hosts_total: 1 }, null, {
				scope: "exposure",
			}),
		).toBe("Checked the only host.");
	});

	it("never claims coverage when nothing was scanned", () => {
		expect(
			vulnCoverageSentence(
				{ hosts_scanned: 2, hosts_not_checked: 1, hosts_total: 4 },
				null,
				{ scope: "exposure" },
			),
		).toBe(
			"Checked 2 of 4 hosts. 1 host has not been scanned yet, so nothing is known about it. 1 host is not checked yet, so nothing is known about its CVEs.",
		);
		expect(vulnCoverageSentence({ hosts_scanned: 0, hosts_total: 3 })).toBe(
			"None of the 3 hosts has been scanned yet, so nothing is known about them.",
		);
		expect(vulnCoverageSentence({})).toMatch(/nothing has been checked/);
	});

	it("states the per-host scan time and scope", () => {
		expect(
			hostVulnCoverageSentence({
				last_scan_at: "2026-12-03T07:00:00Z",
				unconfirmed: 1,
			}),
		).toBe(
			"Most recent scan 3 hours ago. This only covers software the scan could match against known CVE records. 1 unconfirmed match is not counted.",
		);
	});

	it("names hosts that have not reported packages for security update counts", () => {
		const stats = {
			cards: { totalHosts: 40, securityUpdates: 0 },
			charts: {
				updateStatusDistribution: [
					{ filter: "upToDate", count: 38 },
					{ filter: "awaitingData", count: 2 },
				],
			},
		};
		expect(securityUpdatesCoverage(stats)).toEqual({
			suffix: "2 not reported",
			sentence:
				"Counted on 38 of 40 hosts. 2 hosts have not reported their packages yet, so their updates are unknown.",
		});
		expect(
			securityUpdatesCoverage({ cards: { totalHosts: 4 }, charts: {} }),
		).toBeNull();
	});

	it("states compliance coverage without claiming every host", () => {
		expect(
			complianceCoverageSentence({ total_hosts: 6, unscanned: 7 }, [
				{ status: "completed", completed_at: "2026-12-03T08:00:00Z" },
				{ status: "failed", completed_at: "2026-12-03T09:55:00Z" },
				{ status: "completed", completed_at: "2026-12-03T09:30:00Z" },
				{ status: "running", completed_at: null },
			]),
		).toBe(
			"Results cover 6 scanned hosts. 7 hosts have never been scanned, so their compliance is unknown. Most recent completed scan 30 min ago.",
		);
		expect(
			complianceCoverageSentence({ total_hosts: 2, unscanned: 0 }, []),
		).toBe("Results cover 2 scanned hosts.");
		expect(
			complianceCoverageSentence({ total_hosts: 0, unscanned: 4 }, []),
		).toBe(
			"No host has a completed compliance scan yet. 4 hosts have never been scanned, so their compliance is unknown.",
		);
		expect(
			complianceCoverageSentence({ total_hosts: 2, unscanned: 0 }, []),
		).not.toMatch(/\ball\b/);
	});
});
