import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../contexts/ToastContext";
import SettingsHostGroups from "../../pages/settings/SettingsHostGroups";
import { hostGroupsAPI } from "../../utils/api";

let listData = [];

vi.mock("../../utils/api", () => ({
	hostGroupsAPI: {
		list: vi.fn(() => Promise.resolve({ data: listData })),
		create: vi.fn(),
		update: vi.fn(),
		delete: vi.fn(),
		getHosts: vi.fn(() => Promise.resolve({ data: [] })),
	},
}));

const renderPage = (initialEntry = "/settings/host-groups") => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<ToastProvider>
				<MemoryRouter initialEntries={[initialEntry]}>
					<SettingsHostGroups />
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
};

describe("SettingsHostGroups modals", () => {
	it("portals the create modal above the sidebar and removes it on close", () => {
		const { container } = renderPage();
		fireEvent.click(screen.getByRole("button", { name: "Create Group" }));
		const overlay = screen
			.getByRole("heading", { name: "Create Host Group" })
			.closest(".fixed.inset-0");
		expect(container).not.toContainElement(overlay);
		expect(overlay.parentElement).toBe(document.body);
		expect(overlay).toHaveClass("z-[120]");
		fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
		expect(overlay).not.toBeInTheDocument();
	});

	it("initialises the search box from ?search= and filters the groups", async () => {
		listData = [
			{
				id: "1",
				name: "Production",
				description: "Live",
				color: "#3B82F6",
				_count: { hosts: 0 },
			},
			{
				id: "2",
				name: "Staging",
				description: "Pre-production",
				color: "#F59E0B",
				_count: { hosts: 0 },
			},
		];
		renderPage("/settings/host-groups?search=stag");
		const input = await screen.findByRole("textbox", {
			name: "Search host groups",
		});
		expect(input).toHaveValue("stag");
		expect(await screen.findAllByText("Staging")).not.toHaveLength(0);
		expect(screen.queryAllByText("Production")).toHaveLength(0);
		listData = [];
	});

	it("says why a group cannot be deleted", async () => {
		listData = [
			{ id: "1", name: "Web", color: "#3B82F6", _count: { hosts: 0 } },
		];
		hostGroupsAPI.delete.mockRejectedValue({
			response: {
				status: 403,
				data: {
					code: "patching_permission_required",
					group_name: "Web",
					group_deleted: true,
				},
			},
		});
		renderPage();
		fireEvent.click(
			(await screen.findAllByRole("button", { name: /Edit/ }))[0],
		);
		fireEvent.click(
			await screen.findByRole("button", { name: "Delete Group" }),
		);
		const dialog = (
			await screen.findByRole("heading", { name: "Delete Host Group" })
		).closest(".fixed.inset-0");
		fireEvent.click(
			within(dialog).getByRole("button", { name: "Delete Group" }),
		);
		expect(
			await screen.findByText(
				/needs the "Manage Patching" permission\. New hosts from the enrolment tokens of the group "Web"/,
			),
		).toBeVisible();
		listData = [];
	});
});
