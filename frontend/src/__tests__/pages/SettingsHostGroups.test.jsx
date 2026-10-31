import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import SettingsHostGroups from "../../pages/settings/SettingsHostGroups";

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
			<MemoryRouter initialEntries={[initialEntry]}>
				<SettingsHostGroups />
			</MemoryRouter>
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
});
