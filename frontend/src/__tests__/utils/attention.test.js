import { describe, expect, it } from "vitest";
import {
	attentionSentence,
	attentionTone,
	itemActionLabel,
	itemDetail,
} from "../../utils/attention";

const host = (id, title, reasons, extra = {}) => ({
	id: `host-${id}`,
	kind: "host",
	host_id: id,
	title,
	reasons,
	link: `/hosts/${id}`,
	severity: "error",
	...extra,
});

describe("attentionSentence", () => {
	it("names the two most urgent hosts", () => {
		const data = {
			total: 2,
			summary: { total_hosts: 40 },
			items: [
				host("w", "web-01", [{ code: "failed_run", status: "failed" }], {
					kind: "failed_run",
					run_id: "r1",
					link: "/patching/runs/r1",
				}),
				host("d", "db-02", [{ code: "offline" }]),
			],
		};
		expect(attentionSentence(data)).toBe(
			"2 hosts need you: web-01 failed to patch, db-02 is offline.",
		);
	});

	it("counts what is not shown and says things when an alert is listed", () => {
		const data = {
			total: 4,
			summary: {},
			items: [
				{
					id: "alert-a",
					kind: "alert",
					title: "Disk full",
					reasons: [{ code: "critical_alert" }],
				},
				host("d", "db-02", [{ code: "offline" }]),
				host("s", "sec-01", [{ code: "security_updates", count: 1 }]),
			],
		};
		expect(attentionSentence(data)).toBe(
			"4 things need you: a critical alert is not acknowledged, db-02 is offline, and 2 more.",
		);
	});

	it("uses the singular for one host", () => {
		const data = {
			total: 1,
			summary: {},
			items: [host("s", "sec-01", [{ code: "security_updates", count: 3 }])],
		};
		expect(attentionSentence(data)).toBe(
			"1 host needs you: sec-01 has 3 security updates.",
		);
	});

	it("says all hosts are up to date when nothing needs attention", () => {
		expect(
			attentionSentence({
				total: 0,
				items: [],
				summary: { total_hosts: 40, hosts_needing_updates: 0 },
			}),
		).toBe("All 40 hosts are up to date.");
		expect(
			attentionSentence({
				total: 0,
				items: [],
				summary: { total_hosts: 1, hosts_needing_updates: 0 },
			}),
		).toBe("Your host is up to date.");
		expect(
			attentionSentence({
				total: 0,
				items: [],
				summary: { total_hosts: 40, hosts_needing_updates: 3 },
			}),
		).toBe("Nothing needs you right now. 3 of 40 hosts have updates waiting.");
	});

	it("does not call hosts without a package list up to date", () => {
		expect(
			attentionSentence({
				total: 0,
				items: [],
				summary: {
					total_hosts: 6,
					hosts_needing_updates: 0,
					hosts_awaiting_data: 2,
				},
			}),
		).toBe(
			"Nothing needs you right now. 2 hosts have not sent a package list yet.",
		);
	});

	it("does not claim anything about hosts the role cannot see", () => {
		expect(attentionSentence({ total: 0, items: [], summary: {} })).toBe(
			"Nothing needs you right now.",
		);
	});
});

describe("attentionSentence when the list is cut at eight", () => {
	it("says things when an alert is beyond the eight host rows", () => {
		const items = Array.from({ length: 8 }, (_, i) =>
			host(`h${i}`, `host-${i}`, [{ code: "offline" }]),
		);
		expect(
			attentionSentence({
				total: 9,
				truncated: false,
				items,
				summary: { offline_hosts: 8, unacknowledged_error_alerts: 1 },
			}),
		).toBe(
			"9 things need you: host-0 is offline, host-1 is offline, and 7 more.",
		);
	});
});

describe("attentionSentence when a source hit its limit", () => {
	it("counts from the summary at 30 offline hosts", () => {
		const items = Array.from({ length: 8 }, (_, i) =>
			host(`h${i}`, `host-${i}`, [{ code: "offline" }]),
		);
		expect(
			attentionSentence({
				total: 10,
				truncated: true,
				items,
				summary: { offline_hosts: 30, total_hosts: 40 },
			}),
		).toBe(
			"At least 30 hosts need you: host-0 is offline, host-1 is offline, and at least 28 more.",
		);
	});

	it("does not count runs as hosts", () => {
		const items = Array.from({ length: 8 }, (_, i) =>
			host(`h${i}`, `host-${i}`, [{ code: "offline" }]),
		);
		expect(
			attentionSentence({
				total: 10,
				truncated: true,
				items,
				summary: { offline_hosts: 10, failed_runs: 25, awaiting_approval: 30 },
			}),
		).toBe(
			"At least 10 hosts need you: host-0 is offline, host-1 is offline, and at least 8 more.",
		);
	});

	it("does not call it hosts when unseen alerts may be among the rest", () => {
		const items = [host("d", "db-02", [{ code: "offline" }])];
		expect(
			attentionSentence({
				total: 10,
				truncated: true,
				items,
				summary: { offline_hosts: 10, unacknowledged_critical_alerts: 50 },
			}),
		).toBe(
			"At least 50 things need you: db-02 is offline, and at least 49 more.",
		);
	});
});

describe("item helpers", () => {
	it("joins every reason into one detail line", () => {
		const item = host("w", "web-01", [
			{ code: "failed_run", status: "timed_out" },
			{ code: "security_updates", count: 12 },
			{ code: "reboot_needed", detail: "kernel 6.1 installed" },
		]);
		expect(itemDetail(item)).toBe(
			"Patch run timed out. 12 security updates waiting. Reboot needed: kernel 6.1 installed",
		);
	});

	it("says a dry run failed rather than a patch run", () => {
		const item = host("w", "web-01", [
			{ code: "failed_run", status: "failed", dry_run: true },
		]);
		expect(itemDetail(item)).toBe("Dry run failed");
		expect(attentionSentence({ total: 1, items: [item], summary: {} })).toBe(
			"1 host needs you: a dry run on web-01 failed.",
		);
	});

	it("labels the action by what the row leads to", () => {
		expect(
			itemActionLabel({
				kind: "approval",
				run_id: "r",
				link: "/patching/runs/r",
				reasons: [{ code: "approval_yours" }],
			}),
		).toBe("Review");
		expect(
			itemActionLabel({
				kind: "failed_run",
				run_id: "r",
				link: "/patching/runs/r",
				reasons: [{ code: "failed_run" }],
			}),
		).toBe("View run");
		expect(itemActionLabel({ kind: "alert", reasons: [] })).toBe("View alerts");
		expect(itemActionLabel(host("h", "x", [{ code: "offline" }]))).toBe(
			"View host",
		);
	});

	it("picks the tone from the top item", () => {
		expect(attentionTone({ items: [] })).toBe("ok");
		expect(attentionTone({ items: [{ severity: "critical" }] })).toBe("danger");
		expect(attentionTone({ items: [{ severity: "warning" }] })).toBe("warning");
	});

	it("looks at every reason of every item", () => {
		const items = [
			{ severity: "error", reasons: [{ code: "security_updates" }] },
			{
				severity: "warning",
				reasons: [{ code: "approval_yours" }, { code: "failed_run" }],
			},
		];
		expect(attentionTone({ items })).toBe("danger");
		expect(attentionTone({ items: items.slice(0, 1) })).toBe("warning");
	});

	it("counts urgent things that did not fit in the list", () => {
		const items = [
			{ severity: "warning", reasons: [{ code: "approval_yours" }] },
		];
		const summary = { failed_runs: 1 };
		expect(attentionTone({ items, total: 2, summary })).toBe("danger");
		expect(attentionTone({ items, total: 1, summary })).toBe("warning");
	});
});
