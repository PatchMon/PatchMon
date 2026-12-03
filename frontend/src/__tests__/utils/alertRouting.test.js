import { describe, expect, it } from "vitest";
import {
	failureRouteBody,
	routesEventToInternalAlerts,
	unroutedFailureEvents,
	unroutedFailuresMessage,
} from "../../utils/alertRouting";

describe("routesEventToInternalAlerts", () => {
	it("is false with no Internal Alerts rule for the event", () => {
		expect(routesEventToInternalAlerts([], "patch_run_failed")).toBe(false);
		expect(
			routesEventToInternalAlerts(
				[
					{ destination_id: "internal-alerts", event_types: ["host_down"] },
					{ destination_id: "slack", event_types: ["patch_run_failed"] },
				],
				"patch_run_failed",
			),
		).toBe(false);
	});

	it("counts a rule naming the event, all events, or a JSON string", () => {
		for (const event_types of [
			["patch_run_failed"],
			["*"],
			'["patch_run_failed"]',
		]) {
			expect(
				routesEventToInternalAlerts(
					[{ destination_id: "internal-alerts", event_types }],
					"patch_run_failed",
				),
			).toBe(true);
		}
	});
});

describe("unroutedFailureEvents", () => {
	it("lists failed runs, reboots and compliance scans with no rules", () => {
		expect(unroutedFailureEvents([]).map((e) => e.value)).toEqual([
			"patch_run_failed",
			"host_reboot_failed",
			"compliance_scan_failed",
		]);
	});

	it("leaves out failures an Internal Alerts rule covers", () => {
		const routes = [
			{
				destination_id: "internal-alerts",
				event_types: ["patch_run_failed", "compliance_scan_failed"],
			},
			{ destination_id: "slack", event_types: ["host_reboot_failed"] },
		];
		expect(unroutedFailureEvents(routes).map((e) => e.value)).toEqual([
			"host_reboot_failed",
		]);
		expect(
			unroutedFailureEvents([
				{ destination_id: "internal-alerts", event_types: ["*"] },
			]),
		).toEqual([]);
	});

	it("creates the normal rule for one event", () => {
		expect(failureRouteBody("host_reboot_failed")).toEqual({
			destination_id: "internal-alerts",
			event_types: ["host_reboot_failed"],
			min_severity: "informational",
			host_group_ids: [],
			host_ids: [],
			enabled: true,
		});
	});
});

describe("unroutedFailuresMessage", () => {
	it("names the failures that do not reach the Alerts page", () => {
		expect(unroutedFailuresMessage(unroutedFailureEvents([]))).toBe(
			"Failed patch runs, failed reboots and failed compliance scans are not sent to Internal Alerts, so they do not appear on the Alerts page.",
		);
		expect(
			unroutedFailuresMessage([
				{ value: "host_reboot_failed", label: "failed reboots" },
			]),
		).toBe(
			"Failed reboots are not sent to Internal Alerts, so they do not appear on the Alerts page.",
		);
		expect(unroutedFailuresMessage([])).toBe("");
	});
});
