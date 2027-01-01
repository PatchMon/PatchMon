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
	pendingConfigAPI: { resendScanInterval: vi.fn() },
}));

import OpenScapContentLine from "../../components/compliance/OpenScapContentLine";
import SettingsTabRedirect from "../../components/compliance/SettingsTabRedirect";
import HostPolicyTab from "../../components/host/HostPolicyTab";
import ScanIntervalNotice from "../../components/host/ScanIntervalNotice";
import { IntegrationsSection } from "../../components/policies/PolicySettingsSections";
import { ToastProvider } from "../../contexts/ToastContext";
import { complianceAPI } from "../../utils/complianceApi";
import { effectiveRows, hostPolicyAPI } from "../../utils/hostPolicy";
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

describe("the OpenSCAP content of the server", () => {
	const show = () =>
		render(
			<QueryClientProvider client={new QueryClient()}>
				<OpenScapContentLine />
			</QueryClientProvider>,
		);

	it("is one line that opens the details in a dialog", async () => {
		complianceAPI.getSSGInfo.mockResolvedValue({
			version: "0.1.81",
			files: ["ssg-debian13-ds.xml", "ssg-rhel9-ds.xml"],
		});
		show();
		const line = await screen.findByRole("button", {
			name: "OpenSCAP content: SSG 0.1.81",
		});
		expect(screen.queryByRole("dialog")).toBeNull();
		await userEvent.click(line);
		expect(
			screen.getByRole("dialog", { name: "OpenSCAP content on this server" }),
		).toHaveTextContent("Bundled on server: SSG 0.1.81 · 2 files");
		await userEvent.click(screen.getByRole("button", { name: "Close" }));
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it.each([
		[{ version: "", files: ["a.xml"] }, "version unknown"],
		[{ version: "", files: [] }, "none on the server"],
	])("says what is wrong with it", async (info, text) => {
		complianceAPI.getSSGInfo.mockResolvedValue(info);
		show();
		expect(
			await screen.findByRole("button", { name: `OpenSCAP content: ${text}` }),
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

	it("can send a waiting change at once", async () => {
		pendingConfigAPI.resendScanInterval.mockResolvedValue({
			message: "It was sent",
		});
		show({ state: "waiting", agent_minutes: null });
		expect(screen.getByText(/does not have the policy's scan/)).toBeVisible();
		expect(screen.queryByText(/Until then/)).toBeNull();
		await userEvent.click(screen.getByRole("button", { name: "Send now" }));
		await waitFor(() =>
			expect(pendingConfigAPI.resendScanInterval).toHaveBeenCalledWith("h1"),
		);
		expect(await screen.findByText("It was sent")).toBeVisible();
	});

	it("shows what the agent still uses while a change waits", () => {
		show({ state: "waiting", agent_minutes: 1440 }, { canManageHosts: false });
		expect(screen.getByText(/Until then it scans every 1 day/)).toBeVisible();
		expect(screen.queryByRole("button")).toBeNull();
	});
});

describe("sending the scan interval again from the Policy tab", () => {
	const show = async (mode, props, state) => {
		pendingConfigAPI.resendScanInterval.mockReset();
		vi.spyOn(hostPolicyAPI, "getDockerStatus").mockResolvedValue(null);
		vi.spyOn(hostPolicyAPI, "getEffective").mockResolvedValue({
			integrations: {
				compliance_mode: mode,
				compliance_scan_interval_minutes: 360,
			},
			compliance_scan_interval_state: state,
		});
		render(
			<MemoryRouter>
				<QueryClientProvider client={new QueryClient()}>
					<ToastProvider>
						<HostPolicyTab
							hostId="h1"
							osType="linux"
							canManageHosts
							{...props}
						/>
					</ToastProvider>
				</QueryClientProvider>
			</MemoryRouter>,
		);
		await screen.findAllByText("Compliance scanning");
	};
	const links = () => screen.queryAllByRole("button", { name: "Send again" });

	it.each([
		{ delivery: "sent", compliance_scan_interval: "sent" },
		{ delivery: "sending", compliance_scan_interval: "sending" },
		{ delivery: "sent", compliance_scan_interval: "failed" },
	])("is there for a host on a schedule: %o", async (answer) => {
		await show("scheduled");
		expect(screen.queryByText(/does not have the policy's scan/)).toBeNull();
		expect(screen.queryByText(/also applies/)).toBeNull();
		expect(
			screen.getAllByText(/next scan comes one interval later/)[0],
		).toBeVisible();
		pendingConfigAPI.resendScanInterval.mockResolvedValue({
			...answer,
			message: "What the server says",
		});
		await userEvent.click(links()[0]);
		expect(pendingConfigAPI.resendScanInterval).toHaveBeenCalledWith("h1");
		expect(await screen.findByText("What the server says")).toBeVisible();
	});

	it("leaves it to the notice while that is shown", async () => {
		await show("scheduled", {}, { state: "waiting", agent_minutes: null });
		expect(screen.getByRole("button", { name: "Send now" })).toBeVisible();
		expect(links()).toHaveLength(0);
	});

	it("says that it applies pending changes too", async () => {
		await show("scheduled", {
			integrationsData: { pending_config_exists: true },
		});
		expect(screen.getAllByText(/also applies this host's/)[0]).toBeVisible();
	});

	it.each([
		["on_demand", {}],
		["scheduled", { canManageHosts: false }],
	])("is not there for %s with %o", async (mode, props) => {
		await show(mode, props);
		expect(links()).toHaveLength(0);
	});
});
