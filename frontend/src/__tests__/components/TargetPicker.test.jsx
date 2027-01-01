import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { TargetPicker } from "../../components/policies/targets";
import { dashboardAPI, hostGroupsAPI } from "../../utils/api";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
}));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	hostGroupsAPI: { list: vi.fn() },
	dashboardAPI: { getHostOptions: vi.fn() },
}));

const many = (count, name) =>
	Array.from({ length: count }, (_, i) => ({
		id: `${name}${i}`,
		name: `${name} ${i}`,
		friendly_name: `${name} ${i}`,
	}));
const show = (props) =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<TargetPicker onPick={() => {}} {...props} />
		</QueryClientProvider>,
	);
const rows = () => screen.getAllByRole("listitem");

describe("TargetPicker with more matches than it shows", () => {
	beforeEach(() => vi.clearAllMocks());

	it("gives the number of groups until the search narrows them", async () => {
		hostGroupsAPI.list.mockResolvedValue({ data: many(23, "Group") });
		show({ allowHosts: false });
		expect(
			await screen.findByText(
				"Showing the first 20 of 23. Type to narrow the list.",
			),
		).toBeVisible();
		expect(rows()).toHaveLength(20);
		fireEvent.change(screen.getByRole("textbox"), {
			target: { value: "Group 22" },
		});
		await waitFor(() => expect(rows()).toHaveLength(1));
		expect(screen.queryByText(/Showing the first/)).toBeNull();
	});

	it("says nothing when exactly all groups are shown", async () => {
		hostGroupsAPI.list.mockResolvedValue({ data: many(20, "Group") });
		show({ allowHosts: false });
		await screen.findByText("Group 19");
		expect(screen.queryByText(/Showing the first/)).toBeNull();
	});

	it("says that there are more hosts, without a number", async () => {
		hostGroupsAPI.list.mockResolvedValue({ data: [] });
		dashboardAPI.getHostOptions.mockImplementation(({ limit }) =>
			Promise.resolve({ data: many(50, "Host").slice(0, limit) }),
		);
		show({ allowGroups: false });
		expect(
			await screen.findByText("Showing the first 20. Type to narrow the list."),
		).toBeVisible();
		expect(rows()).toHaveLength(20);
	});
});
