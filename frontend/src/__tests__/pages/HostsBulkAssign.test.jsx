import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../contexts/ToastContext";
import Hosts from "../../pages/Hosts";
import api, { adminHostsAPI } from "../../utils/api";
import { DESKTOP_WIDTH, setViewport } from "../viewport";

vi.setConfig({ testTimeout: 15000 });

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));
vi.mock("../../ee/macos/useMacLicenceGate", () => ({
	useMacLicenceGate: () => ({
		locked: false,
		destination: null,
		redirect: vi.fn(),
	}),
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canViewHosts: () => true,
		canViewPackages: () => true,
		canManagePatching: () => true,
		canRebootHosts: () => true,
		canManageHosts: () => true,
	}),
}));
vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	const host = (id, group) => ({
		id,
		api_id: `api-${id}`,
		hostname: id,
		friendly_name: id,
		os_type: "Ubuntu",
		os_version: "22.04",
		status: "active",
		host_group_memberships: [{ host_groups: { id: group, name: group } }],
		updatesCount: 0,
		securityUpdatesCount: 0,
		last_update: new Date().toISOString(),
	});
	return {
		...actual,
		dashboardAPI: {
			getHosts: ok({
				items: [host("alpha", "prod"), host("bravo", "web")],
				total: 2,
				limit: 50,
				offset: 0,
			}),
			getHostFilterOptions: ok({ osDistribution: [] }),
			getHostCounts: ok({ total: 2 }),
			getWsStatusSummary: ok({}),
		},
		hostGroupsAPI: {
			list: ok([
				{ id: "prod", name: "prod" },
				{ id: "linux", name: "linux" },
			]),
		},
		settingsAPI: { getPublic: ok({}), get: ok({}), update: ok({}) },
		userPreferencesAPI: { get: ok({}), update: ok({}) },
		alertsAPI: { getAlertConfigByType: ok({ data: {} }) },
		adminHostsAPI: {
			bulkAddGroups: vi.fn(actual.adminHostsAPI.bulkAddGroups),
		},
	};
});

beforeEach(() => {
	setViewport(DESKTOP_WIDTH);
	localStorage.clear();
	vi.spyOn(api, "post").mockResolvedValue({ data: {} });
	vi.stubGlobal(
		"fetch",
		vi.fn(() => new Promise(() => {})),
	);
});

afterEach(() => {
	vi.unstubAllGlobals();
});

describe("bulk Assign to Group", () => {
	it("needs a group, says why the server refused, and adds the ticked groups", async () => {
		render(
			<QueryClientProvider
				client={
					new QueryClient({ defaultOptions: { queries: { retry: false } } })
				}
			>
				<ToastProvider>
					<MemoryRouter initialEntries={["/hosts"]}>
						<Hosts />
					</MemoryRouter>
				</ToastProvider>
			</QueryClientProvider>,
		);
		for (const name of ["alpha", "bravo"]) {
			const cells = await screen.findAllByText(name);
			const row = cells.map((c) => c.closest("tr")).find(Boolean);
			fireEvent.click(row.querySelector("button"));
		}
		fireEvent.click(
			await screen.findByRole("button", { name: /assign to group/i }),
		);

		const linux = await screen.findByRole("checkbox", { name: "linux" });
		const submit = screen.getByRole("button", { name: "Add to Groups" });
		expect(
			screen.getByText(/keep the groups they are already in/i),
		).toBeInTheDocument();
		expect(submit).toBeDisabled();
		expect(submit).toHaveAccessibleDescription(/select at least one group/i);
		expect(submit).toHaveClass(
			"disabled:opacity-50",
			"disabled:cursor-not-allowed",
		);
		fireEvent.submit(submit.closest("form"));
		expect(adminHostsAPI.bulkAddGroups).not.toHaveBeenCalled();

		fireEvent.click(linux);
		expect(submit).toBeEnabled();
		const busy = "The server is busy with other large requests.";
		api.post.mockRejectedValueOnce({
			response: { status: 503, data: { error: busy } },
		});
		fireEvent.click(submit);
		expect(await screen.findByText(busy)).toBeInTheDocument();
		await waitFor(() => expect(submit).toBeEnabled());
		api.post.mockClear();
		fireEvent.click(submit);
		await waitFor(() =>
			expect(api.post).toHaveBeenCalledWith("/hosts/bulk/groups/add", {
				hostIds: ["alpha", "bravo"],
				groupIds: ["linux"],
			}),
		);
	});
});
