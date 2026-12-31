import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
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

import SettingsTabRedirect from "../../components/compliance/SettingsTabRedirect";
import { IntegrationsSection } from "../../components/policies/PolicySettingsSections";
import OpenScapContentCard from "../../components/settings/OpenScapContentCard";
import { complianceAPI } from "../../utils/complianceApi";
import { effectiveRows } from "../../utils/hostPolicy";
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
