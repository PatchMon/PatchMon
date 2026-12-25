import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

const access = vi.hoisted(() => ({ view: true }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuthOptional: () => ({ canViewHosts: () => access.view }),
}));
vi.mock("../../utils/hypervisorApi", async (importOriginal) => ({
	...(await importOriginal()),
	hypervisorAPI: { readiness: vi.fn() },
}));

vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	dashboardAPI: {
		getHostFilterOptions: () =>
			Promise.resolve({
				data: {
					hypervisors: [
						{ node_host_id: "node-1", node_name: "pve1", platform: "proxmox" },
					],
				},
			}),
	},
}));

import { useNotReadyGate } from "../../components/policies/NotReadyModal";
import { hypervisorAPI } from "../../utils/hypervisorApi";
import {
	REASON_ENTRIES,
	REPORT,
	refused,
} from "../fixtures/hypervisor/readiness";

const send = vi.fn();
let gate;
const Page = () => {
	gate = useNotReadyGate();
	return gate.modal;
};

const Wrapped = () => (
	<QueryClientProvider client={new QueryClient()}>
		<Page />
	</QueryClientProvider>
);

const show = (report = REPORT) => {
	render(<Wrapped />);
	let handled;
	act(() => {
		handled = gate.open(refused(report), {
			verb: "Save",
			fallback: "Could not save",
			send,
			recheck: () => ({ policy_id: "p1" }),
		});
	});
	expect(handled).toBe(true);
	return screen.getByRole("dialog");
};

const button = (name) => screen.getByRole("button", { name });

beforeEach(() => {
	vi.clearAllMocks();
	access.view = true;
	send.mockResolvedValue({});
});

describe("the not-ready window", () => {
	it("ignores errors that are about something else", () => {
		render(<Wrapped />);
		expect(gate.open(new Error("network"), {})).toBe(false);
		expect(
			gate.open({ response: { status: 409, data: { code: "other" } } }, {}),
		).toBe(false);
	});

	it.each(Object.entries(REASON_ENTRIES))(
		"names the host and the reason for %s",
		(_code, entry) => {
			const dialog = show({ ...REPORT, total: 1, hosts: [entry] });
			const item = within(
				within(dialog).getByRole("list", { name: "Not patched until ready" }),
			).getByRole("listitem");
			expect(item).toHaveTextContent("db-01");
			expect(item).not.toHaveTextContent("server text");
			if (entry.fix) {
				expect(
					within(item).getByRole("link", { name: /opens in a new tab/ }),
				).toHaveAttribute(
					"href",
					entry.fix.host_id === "h1" ? "/hosts/h1" : "/hosts/node-1?tab=guests",
				);
			}
			if (entry.waits) expect(item).toHaveTextContent("clear by itself");
		},
	);

	it("starts on Cancel, so Enter never saves by accident", async () => {
		show();
		expect(button("Cancel")).toHaveFocus();
		await userEvent.keyboard("{Enter}");
		expect(send).not.toHaveBeenCalled();
		expect(screen.queryByRole("dialog")).toBeNull();
	});

	it("closes on Escape without saving", async () => {
		show();
		await userEvent.keyboard("{Escape}");
		expect(screen.queryByRole("dialog")).toBeNull();
		expect(send).not.toHaveBeenCalled();
	});

	it("saves and leaves the hosts unpatched, saying so first", async () => {
		const dialog = show();
		expect(dialog).toHaveTextContent(
			"2 hosts will not be patched until they are ready.",
		);
		await userEvent.click(button("Save, do not patch them yet"));
		expect(send).toHaveBeenCalledWith(
			{ acknowledge: "9f3c" },
			{ waiting: 2, without: 0 },
		);
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	});

	it("patches only the ticked hosts without a snapshot", async () => {
		const dialog = show();
		await userEvent.click(button("Patch web-02 without a snapshot"));
		expect(dialog).toHaveTextContent(
			"1 host will not be patched until it is ready.",
		);
		expect(dialog).toHaveTextContent(
			"1 host will be patched without a snapshot.",
		);
		await userEvent.click(button("Save with these choices"));
		expect(send).toHaveBeenCalledWith(
			{ acknowledge: "9f3c", without_snapshot: ["h2"] },
			{ waiting: 1, without: 1 },
		);
	});

	it("ticks and clears all listed hosts at once", async () => {
		show();
		const all = button("Patch all 2 listed hosts without a snapshot");
		await userEvent.click(all);
		expect(button("Save, patch without a snapshot")).toBeEnabled();
		await userEvent.click(all);
		expect(button("Save, do not patch them yet")).toBeEnabled();
	});

	it("shows a changed list instead of saving over it", async () => {
		send.mockRejectedValueOnce(
			refused({
				...REPORT,
				check: "aaaa",
				total: 3,
				hosts: [
					...REPORT.hosts,
					{ ...REASON_ENTRIES.guest_gone, host_id: "h3", host_name: "new-03" },
				],
			}),
		);
		show();
		await userEvent.click(button("Patch web-02 without a snapshot"));
		await userEvent.click(button("Save with these choices"));
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"The list has changed",
		);
		expect(screen.getByText("New in this list")).toBeVisible();
		await userEvent.click(button("Save with these choices"));
		expect(send).toHaveBeenLastCalledWith(
			{ acknowledge: "aaaa", without_snapshot: ["h2"] },
			{ waiting: 2, without: 1 },
		);
	});

	it("checks again without saving, and lets go when all are ready", async () => {
		hypervisorAPI.readiness.mockResolvedValue({
			total: 0,
			check: "",
			hosts: [],
		});
		show();
		await userEvent.click(button("Check again"));
		expect(
			await screen.findByRole("dialog", {
				name: "Every host is ready for a snapshot",
			}),
		).toBeVisible();
		expect(hypervisorAPI.readiness).toHaveBeenCalledWith({ policy_id: "p1" });
		expect(send).not.toHaveBeenCalled();
		await userEvent.click(button("Save"));
		expect(send).toHaveBeenCalledWith({}, { waiting: 0, without: 0 });
	});

	it("keeps the window open and says why when saving fails", async () => {
		send.mockRejectedValueOnce({
			response: { status: 500, data: { error: "Database is away" } },
		});
		show();
		await userEvent.click(button("Save, do not patch them yet"));
		expect(await screen.findByText("Database is away")).toBeVisible();
		expect(screen.getByRole("dialog")).toBeVisible();
	});

	it("tells the truth when the policy patches anyway", async () => {
		const dialog = show({
			...REPORT,
			hosts: REPORT.hosts.map((h) => ({
				...h,
				outcome: "patched_without_snapshot",
			})),
		});
		expect(dialog).toHaveTextContent(
			"2 hosts will be patched without a snapshot.",
		);
		expect(dialog).not.toHaveTextContent("will not be patched");
		expect(dialog).toHaveTextContent("or go on without a snapshot.");
		expect(dialog).not.toHaveTextContent("decide below");
		expect(
			screen.queryByRole("button", { name: /^Patch .* without/ }),
		).toBeNull();
		expect(button("Save, patch without a snapshot")).toBeEnabled();
	});

	it("keeps hosts with different outcomes apart, and only offers a choice where there is one", () => {
		const dialog = show({
			...REPORT,
			hosts: [
				REPORT.hosts[0],
				{ ...REPORT.hosts[1], outcome: "patched_without_snapshot" },
			],
		});
		const waiting = within(dialog).getByRole("list", {
			name: "Not patched until ready",
		});
		const without = within(dialog).getByRole("list", {
			name: "Patched without a snapshot",
		});
		expect(waiting).toHaveTextContent("db-01");
		expect(within(waiting).getAllByRole("button")).toHaveLength(1);
		expect(without).toHaveTextContent("web-02");
		expect(within(without).queryByRole("button")).toBeNull();
		expect(button("Save with these choices")).toBeEnabled();
	});

	it("gives the full path of the file once the kind of hypervisor is known", async () => {
		show({
			...REPORT,
			hosts: [REASON_ENTRIES.snapshots_not_allowed],
			total: 1,
		});
		expect(
			await screen.findByText(/\/etc\/patchmon\/policy\.yaml/),
		).toBeVisible();
	});

	it("says how many hosts are not listed", () => {
		expect(show({ ...REPORT, total: 250 })).toHaveTextContent(
			"And 248 hosts more, not listed here.",
		);
	});

	it("shows no names, links or re-check without permission to view hosts", () => {
		access.view = false;
		const dialog = show({
			...REPORT,
			hosts: REPORT.hosts.map(({ host_name: _name, ...h }) => h),
		});
		expect(within(dialog).getAllByText("A host you cannot see")).toHaveLength(
			2,
		);
		expect(within(dialog).queryByRole("link")).toBeNull();
		expect(screen.queryByRole("button", { name: "Check again" })).toBeNull();
	});
});
