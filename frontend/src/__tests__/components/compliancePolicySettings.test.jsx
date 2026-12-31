import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));
vi.mock("../../hooks/useHasMacHosts", () => ({
	useHasMacHosts: () => false,
	useHasWindowsHosts: () => false,
}));
vi.mock("../../utils/complianceApi", async (importOriginal) => {
	const real = await importOriginal();
	return {
		...real,
		complianceAPI: { ...real.complianceAPI, getSSGInfo: vi.fn() },
	};
});

vi.mock("../../utils/pendingConfig", async (importOriginal) => ({
	...(await importOriginal()),
	pendingConfigAPI: { applyHost: vi.fn() },
}));

import SettingsTabRedirect from "../../components/compliance/SettingsTabRedirect";
import ScanIntervalNotice from "../../components/host/ScanIntervalNotice";
import { IntegrationsSection } from "../../components/policies/PolicySettingsSections";
import OpenScapContentCard from "../../components/settings/OpenScapContentCard";
import { ToastProvider } from "../../contexts/ToastContext";
import { complianceAPI } from "../../utils/complianceApi";
import { effectiveRows } from "../../utils/hostPolicy";
import { pendingConfigAPI } from "../../utils/pendingConfig";
import { inheritanceFor } from "../../utils/policyInheritance";

const INTERVAL = "integrations.compliance_scan_interval_minutes";

describe("the compliance scan interval of a policy", () => {
	it("has the limits of the old setting and says when it is sent", () => {
		render(<IntegrationsSection settings={{}} mode="policy" />);
		const field = screen.getByLabelText("Compliance scan interval");
		expect(field).toHaveAttribute("min", "60");
		expect(field).toHaveAttribute("max", "10080");
		expect(screen.getByText(/without Apply/)).toBeVisible();
	});

	it("names what is inherited", () => {
		expect(inheritanceFor({ mode: "default" }).hint(INTERVAL)).toBe(
			"Built-in: 1 day.",
		);
		expect(
			inheritanceFor({
				mode: "policy",
				defaultSettings: {
					integrations: { compliance_scan_interval_minutes: 360 },
				},
			}).hint(INTERVAL),
		).toBe("Inherits 6 hours from the Default policy.");
	});

	it("is listed for a host that scans on a schedule, and only then", () => {
		const rows = (mode, minutes) =>
			effectiveRows(
				{
					integrations: {
						compliance_mode: mode,
						compliance_scan_interval_minutes: minutes,
					},
				},
				"linux",
			)
				.find((s) => s.id === "integrations")
				.rows.filter((r) => r.key === INTERVAL)
				.map((r) => r.value);
		expect(rows("scheduled", 360)).toEqual(["6 hours"]);
		expect(rows("scheduled", null)).toEqual(["1 day"]);
		expect(rows("on_demand", 360)).toEqual([]);
	});
});

const Where = () => {
	const { pathname, hash } = useLocation();
	return <p>{`${pathname}${hash}`}</p>;
};

describe("the old settings tab", () => {
	const open = (path) =>
		render(
			<MemoryRouter initialEntries={[path]}>
				<Routes>
					<Route
						path="/compliance"
						element={
							<SettingsTabRedirect>
								<p>Compliance page</p>
							</SettingsTabRedirect>
						}
					/>
					<Route path="*" element={<Where />} />
				</Routes>
			</MemoryRouter>,
		);

	it("opens the Default policy at its integrations", () => {
		open("/compliance?tab=settings");
		expect(
			screen.getByText("/policies/policy-default#policy-integrations"),
		).toBeVisible();
	});

	it("leaves the other tabs alone", () => {
		open("/compliance?tab=history");
		expect(screen.getByText("Compliance page")).toBeVisible();
	});
});

describe("the OpenSCAP content card", () => {
	it("shows the version and the number of files", async () => {
		complianceAPI.getSSGInfo.mockResolvedValue({
			version: "0.1.81",
			files: ["ssg-debian13-ds.xml", "ssg-rhel9-ds.xml"],
		});
		render(
			<QueryClientProvider client={new QueryClient()}>
				<OpenScapContentCard />
			</QueryClientProvider>,
		);
		expect(
			await screen.findByText("Bundled on server: SSG 0.1.81 · 2 files"),
		).toBeVisible();
	});
});

describe("what the Policy tab says about the agent's interval", () => {
	const show = (state, props) =>
		render(
			<QueryClientProvider client={new QueryClient()}>
				<ToastProvider>
					<ScanIntervalNotice
						hostId="h1"
						state={state}
						minutes={360}
						canManageHosts
						{...props}
					/>
				</ToastProvider>
			</QueryClientProvider>,
		);

	it("says nothing once the agent was told", () => {
		show({ state: "sent", agent_minutes: 360 });
		expect(screen.queryByText(/scan interval/)).toBeNull();
	});

	it("does not claim an interval nobody told the agent, and can send it", async () => {
		pendingConfigAPI.applyHost.mockResolvedValue({ message: "It was sent" });
		show({ state: "unknown", agent_minutes: null });
		expect(screen.getByText(/no record of telling this agent/)).toBeVisible();
		await userEvent.click(screen.getByRole("button", { name: "Send now" }));
		await waitFor(() =>
			expect(pendingConfigAPI.applyHost).toHaveBeenCalledWith("h1"),
		);
		expect(await screen.findByText("It was sent")).toBeVisible();
	});

	it("shows what the agent still uses while a change waits", () => {
		show({ state: "waiting", agent_minutes: 1440 }, { canManageHosts: false });
		expect(screen.getByText(/Until then it scans every 1 day/)).toBeVisible();
		expect(screen.queryByRole("button")).toBeNull();
	});
});
