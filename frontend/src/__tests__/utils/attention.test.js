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

describe("item helpers", () => {
	it("joins every reason into one detail line", () => {
		const item = host("w", "web-01", [
			{ code: "failed_run", status: "timed_out" },
			{ code: "security_updates", count: 12 },
			{ code: "reboot_needed", detail: "kernel 6.1 installed" },
		]);
		expect(itemDetail(item)).toBe(
			"Patch run timed out. 12 security updates waiting. Restart needed: kernel 6.1 installed",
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
});
