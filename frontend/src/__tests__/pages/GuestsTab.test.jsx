import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const access = vi.hoisted(() => ({ manage: true }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canManageHosts: () => access.manage,
		canManagePatching: () => true,
	}),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() },
	dashboardAPI: { getHostOptions: vi.fn() },
}));

import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import GuestsTab from "../../pages/hostdetail/GuestsTab";
import api, { dashboardAPI } from "../../utils/api";
import { guestList, NOT_A_HYPERVISOR } from "../fixtures/hypervisor/guests";
import { linkedTo, NONE } from "../fixtures/hypervisor/link";
import guestSnapshots from "../fixtures/hypervisor/server/guest_snapshots.json";
import serverGuests from "../fixtures/hypervisor/server/guests.json";
import readiness from "../fixtures/hypervisor/server/readiness.json";

let list;
let hostLink;
let location;
const Probe = () => {
	location = useLocation();
	return null;
};

const show = (entry = "/hosts/node-1?tab=guests") =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<ToastProvider>
				<MemoryRouter initialEntries={[entry]}>
					<ConfirmProvider>
						<GuestsTab
							hostId="node-1"
							host={{ id: "node-1", friendly_name: "pve1" }}
							platform="proxmox"
						/>
						<Probe />
					</ConfirmProvider>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);

const lastParams = () =>
	api.get.mock.calls.filter(([url]) => url === "/hosts/node-1/guests").at(-1)[1]
		.params;

beforeEach(() => {
	vi.clearAllMocks();
	access.manage = true;
	list = guestList();
	hostLink = NONE;
	api.get.mockImplementation((url) =>
		Promise.resolve({
			data: url.endsWith("/hypervisor-link") ? hostLink : list,
		}),
	);
	api.put.mockResolvedValue({ data: {} });
	dashboardAPI.getHostOptions.mockResolvedValue({
		data: [
			{ id: "node-1", friendly_name: "pve1", hostname: "pve1" },
			{ id: "h7", friendly_name: "test-7", hostname: "test-7.lan" },
		],
	});
});

describe("GuestsTab", () => {
	it("lists each guest with its host and how it was linked", async () => {
		show();
		expect(
			await screen.findByText("29 of 37 guests have PatchMon"),
		).toBeVisible();
		const table = screen.getByRole("table");
		expect(
			within(table)
				.getAllByRole("columnheader")
				.map((th) => th.textContent),
		).toEqual(["VMID", "Name", "Type", "State", "PatchMon host", "Link"]);
		const row = within(table).getByRole("row", { name: /112/ });
		expect(row).toHaveTextContent("Container");
		expect(row).toHaveTextContent("MAC address");
		expect(within(row).getByRole("link", { name: "web-02" })).toHaveAttribute(
			"href",
			"/hosts/h2",
		);
	});

	it("filters and searches on the server and keeps both in the address", async () => {
		show("/hosts/node-1?tab=guests&guest_page=2");
		await screen.findByRole("table");
		fireEvent.click(screen.getByRole("radio", { name: "Without" }));
		await waitFor(() => expect(lastParams().filter).toBe("without"));
		fireEvent.change(screen.getByRole("searchbox"), {
			target: { value: "13" },
		});
		await waitFor(() =>
			expect(lastParams()).toEqual({
				filter: "without",
				search: "13",
				limit: 50,
				offset: 0,
			}),
		);
		expect(location.search).toBe(
			"?tab=guests&guest_filter=without&guest_search=13",
		);
	});

	it("pages by the number of matches, not the number of guests", async () => {
		list = guestList({ total: 300, matching: 120 });
		show();
		expect(await screen.findByText("1 to 50 of 120 guests")).toBeVisible();
		fireEvent.click(screen.getByRole("button", { name: "Next" }));
		await waitFor(() => expect(lastParams().offset).toBe(50));
	});

	it("links a guest to a host, warning when that replaces a link", async () => {
		hostLink = linkedTo();
		show();
		const table = await screen.findByRole("table");
		fireEvent.click(
			within(table).getByRole("button", {
				name: "Link VM 131 test-7 to a host",
			}),
		);
		const dialog = await screen.findByRole("dialog", { name: "Link VM 131" });
		const host = await within(dialog).findByRole("radio", { name: /test-7/ });
		expect(within(dialog).queryByRole("radio", { name: /pve1/ })).toBeNull();
		fireEvent.click(host);
		expect(
			await within(dialog).findByText(/already linked to VM 104 on pve1/),
		).toBeVisible();
		fireEvent.click(within(dialog).getByRole("button", { name: "Link" }));
		await waitFor(() =>
			expect(api.put).toHaveBeenCalledWith("/hosts/h7/hypervisor-link", {
				guest_id: "guest-131",
			}),
		);
	});

	it("says how many guests found no room", async () => {
		list = guestList({ left_out: 12 });
		show();
		expect(
			await screen.findByText(
				"12 guests of pve1 are missing or out of date here.",
			),
		).toBeVisible();
		expect(screen.getByText("29 of 37 guests have PatchMon")).toBeVisible();
	});

	it("does not say that a node without room has no guests", async () => {
		list = guestList({
			total: 0,
			with_host: 0,
			matching: 0,
			guests: [],
			left_out: 1,
		});
		show();
		await screen.findByText("1 guest of pve1 is missing or out of date here.");
		expect(screen.queryByText("This hypervisor has no guests")).toBeNull();
	});

	it("gives the exact line to add when the list is not shared", async () => {
		list = guestList({ inventory_allowed: false, guests: [], total: 0 });
		show();
		expect(
			await screen.findByText("pve1 does not share its guest list."),
		).toBeVisible();
		expect(screen.getByText("allow_guest_inventory: true")).toBeVisible();
		expect(screen.getByText("/etc/patchmon/policy.yaml")).toBeVisible();
	});

	it("tells an empty hypervisor from an empty search", async () => {
		list = guestList({ total: 0, with_host: 0, matching: 0, guests: [] });
		const { unmount } = show();
		expect(
			await screen.findByText("This hypervisor has no guests"),
		).toBeVisible();
		unmount();
		list = guestList({ matching: 0, guests: [] });
		show("/hosts/node-1?tab=guests&guest_search=zzz");
		expect(
			await screen.findByText("No guests match your search or filter"),
		).toBeVisible();
	});

	it("explains itself on a host that is not a hypervisor", async () => {
		list = NOT_A_HYPERVISOR;
		show();
		expect(await screen.findByText(/has not sent a guest list/)).toBeVisible();
	});

	it("warns when the list is old", async () => {
		list = guestList({ reported_at: "2026-12-01T00:00:00Z" });
		show();
		expect(
			await screen.findByText(/has not sent its guest list for over an hour/),
		).toBeVisible();
	});

	it("lists snapshots of deleted hosts, and only those, also without a guest list", async () => {
		const base = guestSnapshots.snapshots[0];
		list = NOT_A_HYPERVISOR;
		api.get.mockImplementation((url) =>
			Promise.resolve({
				data: url.endsWith("/guest-snapshots")
					? {
							snapshots: [
								{ ...base, id: "s1", host_id: null, host_name: "old-db" },
								{ ...base, id: "s2", name: "other", host_name: "db-01" },
							],
						}
					: list,
			}),
		);
		show();
		expect(await screen.findByText("old-db")).toBeVisible();
		expect(
			screen.getAllByRole("button", { name: /^Delete snapshot/ }),
		).toHaveLength(1);
		expect(screen.queryByText("other")).toBeNull();
	});

	it("says which links could not be checked", async () => {
		api.post.mockResolvedValue({
			data: { queued: 1, not_ready: [readiness.hosts[1]] },
		});
		show();
		fireEvent.click(
			await screen.findByRole("button", { name: "Verify all links" }),
		);
		expect(
			await screen.findByText(
				/1 host could not be checked\. Snapshots are not allowed on pve1/,
			),
		).toBeVisible();
	});

	it("does not speak of patching when a host is offline for the check", async () => {
		api.post.mockResolvedValue({
			data: {
				queued: 0,
				not_ready: [
					{
						...readiness.hosts[1],
						host_name: "db-01",
						reason: "guest_offline",
					},
				],
			},
		});
		show();
		fireEvent.click(
			await screen.findByRole("button", { name: "Verify all links" }),
		);
		expect(
			await screen.findByText(
				/1 host could not be checked\. The agent on db-01 is offline, so PatchMon cannot check the link\./,
			),
		).toBeVisible();
	});

	it("speaks of no policy or later patching for a deleted host", async () => {
		const base = guestSnapshots.snapshots[0];
		list = NOT_A_HYPERVISOR;
		api.get.mockImplementation((url) =>
			Promise.resolve({
				data: url.endsWith("/guest-snapshots")
					? {
							snapshots: [
								{ ...base, id: "s1", host_id: null, host_name: "old-db" },
								{
									...base,
									id: "s2",
									host_id: null,
									host_name: "old-web",
									stuck_code: "guest_frozen",
									stuck_at: base.taken_at,
									thawed: null,
								},
							],
						}
					: list,
			}),
		);
		const { container } = show();
		expect(await screen.findByText("old-web")).toBeVisible();
		expect(container.textContent).toMatch(/not only the updates\./);
		expect(container.textContent).toMatch(/PatchMon does not repair this\./);
		expect(container.textContent).not.toMatch(
			/next scheduled run|patches nothing on this host/,
		);
		fireEvent.click(
			screen.getByRole("button", { name: "The guest is running again" }),
		);
		const dialog = await screen.findByRole("dialog");
		expect(dialog).toHaveTextContent("PatchMon then closes the alert.");
		expect(dialog).not.toHaveTextContent("patch this host again");
	});

	it("offers no linking to someone who cannot manage hosts", async () => {
		access.manage = false;
		show();
		const row = within(await screen.findByRole("table")).getByRole("row", {
			name: /131/,
		});
		expect(row).toHaveTextContent("Not linked");
		expect(screen.queryByRole("button", { name: /^Link/ })).toBeNull();
	});

	it("names a guest without a name by its ID", async () => {
		const { name: _name, ...unnamed } = serverGuests.guests[2];
		list = guestList({ guests: [unnamed] });
		show();
		const table = await screen.findByRole("table");
		expect(
			within(table).getByRole("button", { name: "Link VM 131 to a host" }),
		).toBeVisible();
		expect(document.body.innerHTML).not.toMatch(/undefined/);
	});
});
