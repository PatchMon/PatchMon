import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({ update: vi.fn() }));
vi.setConfig({ testTimeout: 15000 });
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));
vi.mock("../../ee/macos/useMacLicenceGate", () => ({
	useMacLicenceGate: () => ({ locked: false, destination: null }),
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		user: { id: "u1" },
		canViewHosts: () => true,
		canViewPackages: () => true,
		canManagePatching: () => true,
		canRebootHosts: () => true,
		canManageHosts: () => true,
	}),
}));
vi.mock("../../utils/api", async (importOriginal) => {
	const ok = (data) => () => Promise.resolve({ data });
	const items = ["alpha", "bravo"].map((name) => ({
		id: name,
		friendly_name: name,
		hostname: name,
		status: "active",
		last_update: new Date().toISOString(),
		host_group_memberships: [],
	}));
	return {
		...(await importOriginal()),
		dashboardAPI: {
			getHosts: ok({ items, total: 2, limit: 50, offset: 0 }),
			getHostFilterOptions: ok({ osDistribution: [] }),
			getHostCounts: ok({ total: 2 }),
			getWsStatusSummary: ok({}),
		},
		hostGroupsAPI: { list: ok([]) },
		settingsAPI: { getPublic: ok({}), get: ok({}) },
		userPreferencesAPI: {
			get: ok({ ui_preferences: { favourite_hosts: ["bravo"] } }),
			update: api.update,
		},
		alertsAPI: { getAlertConfigByType: ok({ data: {} }) },
		adminHostsAPI: {},
	};
});

import { ToastProvider } from "../../contexts/ToastContext";
import Hosts from "../../pages/Hosts";
import { DESKTOP_WIDTH, MOBILE_WIDTH, setViewport } from "../viewport";

const Where = () => (
	<output data-testid="where">{useLocation().pathname}</output>
);

beforeEach(() => {
	localStorage.clear();
	api.update.mockReset().mockResolvedValue({ data: {} });
	vi.stubGlobal(
		"fetch",
		vi.fn(async () => ({ ok: true, json: async () => ({ data: {} }) })),
	);
});
afterEach(() => vi.unstubAllGlobals());

describe("favourite star on the host list", () => {
	it.each([
		["desktop table", DESKTOP_WIDTH],
		["mobile card", MOBILE_WIDTH],
	])(
		"toggles from the %s without selecting or opening",
		async (_label, width) => {
			setViewport(width);
			const { container } = render(
				<QueryClientProvider client={new QueryClient()}>
					<ToastProvider>
						<MemoryRouter initialEntries={["/hosts"]}>
							<Hosts />
							<Where />
						</MemoryRouter>
					</ToastProvider>
				</QueryClientProvider>,
			);
			const star = await screen.findByRole("button", {
				name: "Favourite alpha",
			});
			await waitFor(() =>
				expect(
					screen.getByRole("button", { name: "Favourite bravo" }),
				).toHaveAttribute("aria-pressed", "true"),
			);
			fireEvent.click(screen.getByRole("button", { name: "Select bravo" }));
			fireEvent.click(star);
			await waitFor(() =>
				expect(api.update).toHaveBeenCalledWith({
					for_user: "u1",
					favourite_hosts: ["bravo", "alpha"],
				}),
			);
			expect(
				screen.getByRole("button", { name: "Select alpha" }),
			).toHaveAttribute("aria-pressed", "false");
			expect(screen.getByTestId("where")).toHaveTextContent("/hosts");
			expect(container.querySelectorAll("[data-host-row]")).toHaveLength(2);
		},
	);
});
