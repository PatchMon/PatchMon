import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import {
	canOpenLicencePage,
	LicenceNavDot,
	LicenceNavText,
	licenceEditionText,
	licenceNavLabel,
	licenceNavStatus,
} from "../../components/licence/LicenceNavItem";

const has =
	(...perms) =>
	(p) =>
		perms.includes(p);

describe("licenceEditionText", () => {
	it.each([
		[{ edition: "ce" }, "Community"],
		[{ edition: "pro", plan: "community" }, "Registered"],
		[{ edition: "pro", trial: true }, "PRO trial"],
		[{ edition: "pro" }, "PRO"],
		[{ edition: "pro", cloud: true, label: "Cloud Free" }, "Cloud Free"],
		[{ edition: "pro", cloud: true, label: "Cloud Pro" }, "Cloud Pro"],
		[{ edition: "pro", label: "Pro Trial", trial: true }, "Pro Trial"],
	])("names %j as %s", (entitlements, text) => {
		expect(licenceEditionText(entitlements)).toBe(text);
	});

	it("is empty while entitlements load", () => {
		expect(licenceEditionText(undefined)).toBe("");
	});
});

describe("licenceNavStatus", () => {
	const base = { state: "active", trial: false, seats: {}, flags: [] };

	it("says nothing when nothing matters", () => {
		expect(licenceNavStatus(base)).toBeNull();
		expect(licenceNavStatus(null)).toBeNull();
	});

	it("counts down a trial, warning in its last week", () => {
		expect(
			licenceNavStatus({ ...base, trial: true, days_left: { term: 12 } }),
		).toEqual({ text: "Trial: 12 days left", severity: "info" });
		expect(
			licenceNavStatus({ ...base, trial: true, days_left: { term: 1 } }),
		).toEqual({ text: "Trial: 1 day left", severity: "warning" });
	});

	it("shows the expiry only when the licence server sends term_ending", () => {
		const ending = {
			...base,
			days_left: { term: 20 },
			online: { notices: [{ code: "term_ending", message: "x" }] },
		};
		expect(licenceNavStatus(ending)).toEqual({
			text: "Expires in 20 days",
			severity: "warning",
		});
		expect(
			licenceNavStatus({ ...ending, days_left: { term: 5 } }).severity,
		).toBe("danger");
		expect(licenceNavStatus({ ...ending, online: { notices: [] } })).toBeNull();
	});

	it("counts down an offline file from 30 days before it ends", () => {
		const offline = (document, over) => ({
			...base,
			licence: { mode: "offline" },
			days_left: { term: 400, document },
			...over,
		});
		expect(licenceNavStatus(offline(31))).toBeNull();
		expect(licenceNavStatus(offline(30))).toEqual({
			text: "Expires in 30 days",
			severity: "warning",
		});
		expect(licenceNavStatus(offline(3)).severity).toBe("danger");
		expect(
			licenceNavStatus(offline(3, { licence: { mode: "online" } })),
		).toBeNull();
	});

	it("counts down the grace period of an offline file, not of an online licence", () => {
		const grace = (mode) => ({
			...base,
			state: "grace",
			licence: { mode },
			days_left: { term: 0, document: 0, grace: 12 },
		});
		expect(licenceNavStatus(grace("offline"))).toEqual({
			text: "Grace: 12 days left",
			severity: "danger",
		});
		expect(licenceNavStatus(grace("online"))).toBeNull();
	});

	it("marks an ended trial and a read-only licence as danger", () => {
		expect(
			licenceNavStatus({
				...base,
				state: "read_only",
				trial: true,
				days_left: { term: 0 },
			}),
		).toEqual({ text: "Trial ended", severity: "danger" });
		expect(
			licenceNavStatus({ ...base, state: "invalid", trial: true }),
		).toEqual({ text: "Trial ended", severity: "danger" });
		expect(licenceNavStatus({ ...base, state: "read_only" })).toEqual({
			text: "Read-only",
			severity: "danger",
		});
		expect(licenceNavStatus({ ...base, state: "unlicensed" })).toBeNull();
		expect(licenceNavStatus({ ...base, state: "invalid" })).toBeNull();
	});

	it("flags over limit from the seats or the status flag, above anything else", () => {
		expect(licenceNavStatus({ ...base, seats: { over: true } })).toEqual({
			text: "Over limit",
			severity: "danger",
		});
		expect(
			licenceNavStatus({
				...base,
				trial: true,
				days_left: { term: 2 },
				flags: ["over_limit"],
			}),
		).toEqual({ text: "Over limit", severity: "danger" });
	});
});

describe("licence nav pieces", () => {
	it("labels the item for screen readers and tooltips", () => {
		expect(licenceNavLabel("PRO", null)).toBe("Licence: PRO");
		expect(licenceNavLabel("PRO trial", { text: "Trial: 3 days left" })).toBe(
			"Licence: PRO trial. Trial: 3 days left",
		);
		expect(licenceNavLabel("", null)).toBe("Licence");
	});

	it("colours the status by severity and plain text otherwise", () => {
		const { rerender } = render(
			<LicenceNavText
				edition="PRO"
				status={{ text: "Over limit", severity: "danger" }}
			/>,
		);
		expect(screen.getByTestId("licence-nav-edition")).toHaveTextContent("PRO");
		expect(screen.getByTestId("licence-nav-status")).toHaveClass(
			"text-danger-600",
		);
		rerender(<LicenceNavText edition="Community" status={null} />);
		expect(screen.queryByTestId("licence-nav-status")).toBeNull();
		expect(document.querySelector("a, button")).toBeNull();
	});

	it("shows a dot in the collapsed sidebar only for warnings", () => {
		const { rerender } = render(
			<LicenceNavDot status={{ text: "x", severity: "warning" }} />,
		);
		expect(screen.getByTestId("licence-nav-dot")).toHaveClass("bg-warning-500");
		rerender(<LicenceNavDot status={{ text: "x", severity: "info" }} />);
		expect(screen.queryByTestId("licence-nav-dot")).toBeNull();
		rerender(<LicenceNavDot status={null} />);
		expect(screen.queryByTestId("licence-nav-dot")).toBeNull();
	});

	it("opens for licence managers, and billing managers on Cloud only", () => {
		expect(
			canOpenLicencePage({ hasPermission: has("can_manage_license") }),
		).toBe(true);
		expect(
			canOpenLicencePage({
				adminMode: true,
				hasPermission: has("can_manage_billing"),
			}),
		).toBe(true);
		expect(
			canOpenLicencePage({ hasPermission: has("can_manage_billing") }),
		).toBe(false);
	});
});
