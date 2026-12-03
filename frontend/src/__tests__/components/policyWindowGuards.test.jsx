import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({
	listAssignments: vi.fn(),
	addAssignment: vi.fn(),
	groups: vi.fn(),
}));

vi.mock("../../utils/policiesApi", async (orig) => {
	const real = await orig();
	return {
		...real,
		policiesAPI: {
			...real.policiesAPI,
			listAssignments: api.listAssignments,
			addAssignment: api.addAssignment,
		},
	};
});

vi.mock("../../queries/pageQueries", async (orig) => {
	const real = await orig();
	return {
		...real,
		hostGroupsQuery: { queryKey: ["hostGroups"], queryFn: api.groups },
		hostNamesQuery: { queryKey: ["hostOptions"], queryFn: () => [] },
	};
});

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
}));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }),
}));

import AssignmentsPanel, {
	automaticAssignConfirm,
} from "../../components/policies/AssignmentsPanel";
import PolicyList from "../../components/policies/PolicyList";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { setGlobalTimezone } from "../../utils/api";

const recurring = {
	trigger: "recurring",
	recurrence: "weekly",
	weekdays: [0],
	window_start: "02:00",
	timezone: "Europe/London",
	scope: "security",
};

const renderPanel = (policy, inherited) => {
	const qc = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={qc}>
			<MemoryRouter>
				<ConfirmProvider>
					<AssignmentsPanel policy={policy} canWrite inherited={inherited} />
				</ConfirmProvider>
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

describe("assigning a group to an automatic policy", () => {
	beforeEach(() => {
		api.listAssignments.mockResolvedValue([]);
		api.addAssignment.mockResolvedValue({});
		api.groups.mockResolvedValue([
			{ id: "g1", name: "Production", _count: { hosts: 8 } },
		]);
	});

	it("asks first, naming the policy, the window and the host count", async () => {
		const user = userEvent.setup();
		renderPanel({
			id: "p1",
			name: "Weekly",
			settings: { version: 1, schedule: recurring },
		});
		await user.click(await screen.findByRole("button", { name: /Production/ }));
		const dialog = await screen.findByRole("dialog");
		expect(dialog).toHaveTextContent("Turn on automatic patching?");
		expect(dialog).toHaveTextContent('"Weekly"');
		expect(dialog).toHaveTextContent("the 8 hosts in group Production");
		expect(dialog).toHaveTextContent("Weekly on Sun at 02:00");
		expect(api.addAssignment).not.toHaveBeenCalled();

		await user.click(within(dialog).getByRole("button", { name: "Cancel" }));
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
		expect(api.addAssignment).not.toHaveBeenCalled();

		await user.click(screen.getByRole("button", { name: /Production/ }));
		await user.click(
			within(await screen.findByRole("dialog")).getByRole("button", {
				name: "Assign and patch automatically",
			}),
		);
		await waitFor(() =>
			expect(api.addAssignment).toHaveBeenCalledWith("p1", "group", "g1"),
		);
	});

	it("assigns a manual policy straight away", async () => {
		const user = userEvent.setup();
		renderPanel({ id: "p2", name: "Manual", settings: { version: 1 } });
		await user.click(await screen.findByRole("button", { name: /Production/ }));
		await waitFor(() =>
			expect(api.addAssignment).toHaveBeenCalledWith("p2", "group", "g1"),
		);
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it("uses the trigger the policy inherits from the Default policy", () => {
		const ask = automaticAssignConfirm({
			policy: { name: "P", settings: { version: 1 } },
			inherited: { trigger: "on_available" },
			target: { type: "host", name: "web-01" },
			hostCount: 1,
		});
		expect(ask?.message).toContain("host web-01");
		expect(
			automaticAssignConfirm({
				policy: { name: "P", settings: { schedule: { trigger: "manual" } } },
				inherited: { trigger: "recurring" },
				target: { type: "host", name: "web-01" },
			}),
		).toBeNull();
	});

	it("names the time zone the window opens in", async () => {
		expect(
			automaticAssignConfirm({
				policy: { name: "P", settings: { schedule: recurring } },
				target: { type: "host", name: "web-01" },
				orgTimezone: "America/New_York",
			}).message,
		).toContain("Schedule: Weekly on Sun at 02:00 (Europe/London).");
		const { timezone: _tz, ...zoneless } = recurring;
		expect(
			automaticAssignConfirm({
				policy: { name: "P", settings: { schedule: zoneless } },
				target: { type: "host", name: "web-01" },
				orgTimezone: "America/New_York",
			}).message,
		).toContain(
			"Schedule: Weekly on Sun at 02:00 (organisation time zone, America/New_York).",
		);
		expect(
			automaticAssignConfirm({
				policy: { name: "P", settings: { schedule: zoneless } },
				target: { type: "host", name: "web-01" },
			}).message,
		).toContain("Schedule: Weekly on Sun at 02:00 (organisation time zone).");

		setGlobalTimezone("Asia/Tokyo");
		try {
			const user = userEvent.setup();
			renderPanel({
				id: "p3",
				name: "Zoneless",
				settings: { version: 1, schedule: zoneless },
			});
			await user.click(
				await screen.findByRole("button", { name: /Production/ }),
			);
			expect(await screen.findByRole("dialog")).toHaveTextContent(
				"Weekly on Sun at 02:00 (organisation time zone, Asia/Tokyo)",
			);
		} finally {
			setGlobalTimezone(null);
		}
	});

	it("warns when the window is incomplete", () => {
		const ask = automaticAssignConfirm({
			policy: {
				name: "P",
				settings: { schedule: { trigger: "recurring", scope: "security" } },
			},
			target: { type: "group", name: "Production" },
			hostCount: 8,
		});
		expect(ask.warning).toMatch(/incomplete/);
	});
});

describe("the policy list", () => {
	it("flags a recurring policy whose window can never open", () => {
		render(
			<MemoryRouter>
				<PolicyList
					canWrite={false}
					onReorder={() => {}}
					policies={[
						{
							id: "a",
							name: "Broken",
							priority: 10,
							settings: {
								version: 1,
								schedule: { trigger: "recurring", scope: "security" },
							},
						},
						{
							id: "b",
							name: "Fine",
							priority: 20,
							settings: { version: 1, schedule: recurring },
						},
						{
							id: "d",
							name: "Default",
							is_default: true,
							priority: 0,
							settings: { version: 1 },
						},
					]}
				/>
			</MemoryRouter>,
		);
		const rows = screen.getAllByRole("row");
		expect(within(rows[1]).getByText(/Window incomplete/)).toBeTruthy();
		expect(within(rows[2]).queryByText(/Window incomplete/)).toBeNull();
	});
});
