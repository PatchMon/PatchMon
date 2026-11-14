import { describe, expect, it } from "vitest";
import {
	failedRunsRouteBody,
	routesEventToInternalAlerts,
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

	it("creates the normal rule", () => {
		expect(failedRunsRouteBody.destination_id).toBe("internal-alerts");
		expect(failedRunsRouteBody.event_types).toEqual(["patch_run_failed"]);
	});
});
