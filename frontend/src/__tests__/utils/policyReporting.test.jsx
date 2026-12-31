import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

let mayViewReports;
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ canViewReports: () => mayViewReports }),
}));
vi.mock("../../utils/api", async (importOriginal) => {
	const real = await importOriginal();
	return {
		...real,
		settingsAPI: { ...real.settingsAPI, getPublic: vi.fn() },
		alertsAPI: { ...real.alertsAPI, getAlertConfigByType: vi.fn() },
	};
});

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));

import HostStatusPills from "../../components/HostStatusPills";
import { ReportingSection } from "../../components/policies/PolicySettingsSections";
import { navEntries } from "../../components/policies/policyNav";
import { alertsAPI, settingsAPI } from "../../utils/api";
import { effectiveRows, sourceBadge } from "../../utils/hostPolicy";
import { hostStatusSentence } from "../../utils/hostStatusSentence";
import { cardForErrorKey, inheritanceFor } from "../../utils/policyInheritance";
import { setSetting, settingsForWrite } from "../../utils/policySettings";

const ALERTS = "reporting.host_down_alerts";
const SECONDS = "reporting.host_down_threshold_seconds";

const server = (alerts, type) => {
	settingsAPI.getPublic.mockResolvedValue({ data: { alerts_enabled: alerts } });
	alertsAPI.getAlertConfigByType.mockResolvedValue({
		data: { data: { is_enabled: type } },
	});
};

const show = (props) =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter>
				<ReportingSection onChange={() => {}} mode="policy" {...props} />
			</MemoryRouter>
		</QueryClientProvider>,
	);

beforeEach(() => {
	vi.clearAllMocks();
	mayViewReports = true;
	server(true, true);
});

describe("when the server raises no host agent down alerts", () => {
	it.each([
		["policy", true, false],
		["override", true, false],
		["override", false, true],
	])(
		"says so in the %s form (alerts %s, type %s)",
		async (mode, alerts, type) => {
			server(alerts, type);
			show({ mode });
			expect(await screen.findByRole("status")).toHaveTextContent(
				/off for the whole server/,
			);
			expect(
				screen.getByRole("link", { name: "Open Alert Lifecycle" }),
			).toHaveAttribute("href", "/reporting?tab=alert-settings");
		},
	);

	it("says nothing while both are on", async () => {
		show();
		await waitFor(() =>
			expect(alertsAPI.getAlertConfigByType).toHaveBeenCalled(),
		);
		expect(screen.queryByRole("status")).toBeNull();
	});

	it("gives no link, and asks for no alert settings, without View Reports", async () => {
		mayViewReports = false;
		server(false, true);
		show();
		expect(await screen.findByRole("status")).toBeVisible();
		expect(screen.queryByRole("link")).toBeNull();
		expect(alertsAPI.getAlertConfigByType).not.toHaveBeenCalled();
	});
});

describe("the Reporting section of a policy", () => {
	it("is in the editor and in the host override", () => {
		for (const override of [false, true]) {
			const keys = navEntries({ prefix: "p-", override }).map((e) => e.key);
			expect(keys).toContain("reporting");
		}
		expect(cardForErrorKey(SECONDS)).toBe("reporting");
	});

	it("saves a choice and drops it again on Inherit", () => {
		const off = setSetting(undefined, "reporting", "host_down_alerts", false);
		expect(settingsForWrite(off, { override: true })).toEqual({
			version: 1,
			reporting: { host_down_alerts: false },
		});
		expect(
			settingsForWrite(
				setSetting(off, "reporting", "host_down_alerts", undefined),
			),
		).toEqual({ version: 1 });
	});

	it("names what is inherited", () => {
		expect(inheritanceFor({ mode: "default" }).hint(ALERTS)).toBe(
			"Not set follows the global alert settings.",
		);
		const policy = inheritanceFor({
			mode: "policy",
			defaultSettings: { reporting: { host_down_threshold_seconds: 90 } },
		});
		expect(policy.hint(SECONDS)).toBe(
			"Inherits 90 seconds from the Default policy.",
		);
		expect(policy.hint(ALERTS)).toBe("Inherits the global alert settings.");
		const override = inheritanceFor({
			mode: "override",
			effective: {
				reporting: {
					host_down_alerts: false,
					host_down_threshold_seconds: null,
				},
				sources: {
					[ALERTS]: { kind: "group", policy_id: "q", policy_name: "Quiet" },
					[SECONDS]: { kind: "alert_settings" },
				},
			},
		});
		expect(override.hint(ALERTS)).toBe("Inherits Off from Quiet.");
		expect(override.hint(SECONDS)).toBe("Inherits the global alert settings.");
	});

	it("shows the controls and says when On does nothing", () => {
		const onChange = vi.fn();
		show({ settings: { reporting: { host_down_alerts: false } }, onChange });
		const group = screen.getByRole("radiogroup", {
			name: "Host agent down alerts",
		});
		expect(group).toHaveTextContent("Inherit");
		screen.getByRole("radio", { name: "On" }).click();
		expect(onChange).toHaveBeenCalledWith(
			"reporting",
			"host_down_alerts",
			true,
		);
		expect(screen.getByLabelText("Regular check: down after")).toHaveAttribute(
			"min",
			"1",
		);
		expect(screen.getByText(/On has no effect while alerts/)).toBeVisible();
		expect(
			screen.getByText(/A dropped connection raises the alert at once/),
		).toBeVisible();
	});
});

describe("the host's effective policy", () => {
	const section = (effective) =>
		effectiveRows(effective, "linux").find((s) => s.id === "reporting");

	it("lists the values with where they come from", () => {
		const rows = section({
			reporting: { host_down_alerts: false, host_down_threshold_seconds: null },
			sources: {
				[ALERTS]: { kind: "host" },
				[SECONDS]: { kind: "alert_settings" },
			},
		}).rows;
		expect(rows.map((r) => r.value)).toEqual([
			"Off",
			"As in the global alert settings",
		]);
		expect(rows.map((r) => sourceBadge(r.source).label)).toEqual([
			"Host override",
			"Global alert settings",
		]);
	});
});

describe("the threshold of the host's policy", () => {
	const host = {
		friendly_name: "web",
		last_update: new Date().toISOString(),
		status: "active",
	};
	const ws = { connected: false, secure: true, disconnected_seconds_ago: 60 };

	it("decides the WS pill and the status sentence", () => {
		const { rerender } = render(
			<HostStatusPills
				host={host}
				wsStatus={ws}
				hostDownThresholdSeconds={30}
			/>,
		);
		expect(screen.getByText("WSS offline")).toBeInTheDocument();
		const patient = { ...host, host_down_threshold_seconds: 300 };
		rerender(
			<HostStatusPills
				host={patient}
				wsStatus={ws}
				hostDownThresholdSeconds={30}
			/>,
		);
		expect(screen.getByText("WSS reconnecting")).toBeInTheDocument();
		expect(hostStatusSentence({ host: patient, wsStatus: ws })).not.toMatch(
			/offline/,
		);
		expect(hostStatusSentence({ host, wsStatus: ws })).toMatch(/offline/);
	});
});
