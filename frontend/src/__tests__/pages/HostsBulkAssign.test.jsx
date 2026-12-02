import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Hosts from "../../pages/Hosts";
import { adminHostsAPI, dashboardAPI } from "../../utils/api";

const { host } = vi.hoisted(() => ({
	host: (id, name, groupIds) => ({
		id,
		api_id: `api-${id}`,
		hostname: name,
		friendly_name: name,
		os_type: "Ubuntu",
		os_version: "22.04",
		status: "active",
		host_group_memberships: groupIds.map((g) => ({
			host_groups: { id: g, name: g },
		})),
		updatesCount: 0,
		securityUpdatesCount: 0,
		last_update: new Date().toISOString(),
	}),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canManageHosts: () => true,
		canManagePatching: () => true,
		hasModule: () => true,
	}),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn() }),
}));

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		dashboardAPI: {
			getHosts: ok({
				// Issue #1245: host A in Prod, host B in Web.
				items: [host("a", "host-a", ["prod"]), host("b", "host-b", ["web"])],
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
				{ id: "prod", name: "Prod" },
				{ id: "web", name: "Web" },
				{ id: "linux", name: "Linux" },
			]),
		},
		settingsAPI: { getPublic: ok({}), get: ok({}), update: ok({}) },
		userPreferencesAPI: { get: ok({}), update: ok({}) },
		alertsAPI: { getAlertConfigByType: ok({ data: {} }) },
		adminHostsAPI: {
			bulkUpdateGroups: ok({}),
			bulkChangeGroups: ok({}),
		},
	};
});

const selectHost = async (name) => {
	const cells = await screen.findAllByText(name);
	const row = cells.map((c) => c.closest("tr")).find(Boolean);
	fireEvent.click(row.querySelector("button"));
};

const groupCheckbox = (name) =>
	screen
		.getByText(name, { selector: "div" })
		.closest("label")
		.querySelector("input");

const renderHosts = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={["/hosts"]}>
				<Hosts />
			</MemoryRouter>
		</QueryClientProvider>,
	);

// getByText: role queries compute accessibility for the whole page, which is
// slow enough here to time out on a busy machine.
const openModal = async () => {
	fireEvent.click(screen.getByText(/assign to group/i).closest("button"));
	await screen.findByText("Linux", { selector: "div" });
};

beforeEach(() => {
	vi.clearAllMocks();
	dashboardAPI.getHosts.mockReset();
	localStorage.clear();
	vi.stubGlobal(
		"fetch",
		vi.fn(() =>
			Promise.resolve({ ok: true, json: () => Promise.resolve({ data: {} }) }),
		),
	);
});

describe("bulk Assign to Group", () => {
	it("shows current groups and only adds the checked one", async () => {
		renderHosts();

		await selectHost("host-a");
		await selectHost("host-b");
		await openModal();

		// Each group is in one of the two hosts: shown as partly checked.
		for (const name of ["Prod", "Web"]) {
			expect(groupCheckbox(name).checked).toBe(false);
			expect(groupCheckbox(name).indeterminate).toBe(true);
		}
		expect(groupCheckbox("Linux").indeterminate).toBe(false);

		fireEvent.click(groupCheckbox("Linux"));
		fireEvent.click(screen.getByText("Assign to Groups"));

		await waitFor(() =>
			expect(adminHostsAPI.bulkChangeGroups).toHaveBeenCalledWith(
				["a", "b"],
				["linux"],
				[],
			),
		);
		expect(adminHostsAPI.bulkUpdateGroups).not.toHaveBeenCalled();
	});

	it("treats hosts on another page as unknown", async () => {
		dashboardAPI.getHosts.mockImplementation((params) => {
			const second = Number(params?.offset) > 0;
			return Promise.resolve({
				data: {
					items: [second ? host("b", "host-b", []) : host("a", "host-a", [])],
					total: 51,
					limit: 50,
					offset: second ? 50 : 0,
				},
			});
		});
		renderHosts();

		await selectHost("host-a");
		fireEvent.click(screen.getByLabelText("Next hosts page"));
		await selectHost("host-b");
		await openModal();

		screen.getByText("and 1 not on this page");
		// host-a's groups are not loaded, so no group may look unassigned.
		for (const name of ["Prod", "Web", "Linux"]) {
			expect(groupCheckbox(name).indeterminate).toBe(true);
		}
		// Mixed -> checked -> unchecked: removed even though nobody loaded has it.
		fireEvent.click(groupCheckbox("Prod"));
		fireEvent.click(groupCheckbox("Prod"));
		fireEvent.click(screen.getByText("Assign to Groups"));
		await waitFor(() =>
			expect(adminHostsAPI.bulkChangeGroups).toHaveBeenCalledWith(
				["a", "b"],
				[],
				["prod"],
			),
		);
	});

	it("shows why an update failed and keeps the dialog open", async () => {
		adminHostsAPI.bulkChangeGroups.mockRejectedValueOnce({
			response: { data: { error: "One or more host groups not found" } },
		});
		renderHosts();

		await selectHost("host-a");
		await openModal();
		fireEvent.click(groupCheckbox("Linux"));
		fireEvent.click(screen.getByText("Assign to Groups"));

		await screen.findByText("One or more host groups not found");
		fireEvent.click(screen.getByText("Cancel"));
		await openModal();
		expect(screen.queryByText("One or more host groups not found")).toBeNull();
	});
});
