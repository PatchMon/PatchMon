import { describe, expect, it } from "vitest";
import { isCardPermitted } from "../../components/dashboard/cardPermissions";

const WIDGETS = {
	compliance: ["complianceHostStatus"],
	patching: ["patchingRunStatus"],
	alerting: ["alertStatusBoxes", "deliveryByDestination"],
};

const allow = (...keys) => Object.fromEntries(keys.map((k) => [k, true]));
const permitted = (cardId, permissions) =>
	isCardPermitted(cardId, permissions, WIDGETS);

describe("dashboard card permissions", () => {
	const dashboardOnly = allow("can_view_dashboard");

	it("hides cards whose endpoints a dashboard-only role cannot load", () => {
		for (const cardId of [
			"recentCollection",
			"packageTrends",
			"recentUsers",
			"complianceStats",
			"complianceHostStatus",
			"patchingRunStatus",
			"alertStatusBoxes",
			"deliveryByDestination",
		]) {
			expect(permitted(cardId, dashboardOnly)).toBe(false);
		}
	});

	it("keeps stats-backed cards for a dashboard-only role", () => {
		expect(permitted("totalHosts", dashboardOnly)).toBe(true);
		expect(permitted("osDistribution", dashboardOnly)).toBe(true);
	});

	it("matches each card to the permission its endpoint checks", () => {
		expect(permitted("recentCollection", allow("can_view_hosts"))).toBe(true);
		expect(permitted("packageTrends", allow("can_view_packages"))).toBe(true);
		expect(permitted("recentUsers", allow("can_view_users"))).toBe(true);
		expect(permitted("patchingRunStatus", allow("can_view_hosts"))).toBe(true);
		expect(permitted("complianceHostStatus", allow("can_view_hosts"))).toBe(
			false,
		);
		expect(
			permitted(
				"complianceHostStatus",
				allow("can_view_hosts", "can_view_reports"),
			),
		).toBe(true);
		expect(
			permitted(
				"alertStatusBoxes",
				allow("can_view_hosts", "can_view_reports"),
			),
		).toBe(true);
		expect(
			permitted(
				"deliveryByDestination",
				allow("can_view_hosts", "can_view_reports"),
			),
		).toBe(false);
		expect(
			permitted(
				"deliveryByDestination",
				allow(
					"can_view_hosts",
					"can_manage_notifications",
					"can_view_notification_logs",
				),
			),
		).toBe(true);
	});

	it("denies everything gated while permissions are unknown", () => {
		expect(permitted("recentCollection", null)).toBe(false);
		expect(permitted("totalHosts", null)).toBe(true);
	});
});
