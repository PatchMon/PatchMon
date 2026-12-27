import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	fireEvent,
	render,
	screen,
	waitFor,
	within,
} from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const access = vi.hoisted(() => ({ manage: true }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canManageHosts: () => access.manage,
		canManagePatching: () => access.manage,
	}),
}));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() },
	dashboardAPI: { getHostFilterOptions: vi.fn(), getHostOptions: vi.fn() },
}));

import HypervisorCard from "../../components/host/HypervisorCard";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import api, { dashboardAPI } from "../../utils/api";
import {
	AMBIGUOUS,
	CANDIDATES,
	GUEST,
	linkedTo,
	NODE,
	NONE,
	UNLINKED,
} from "../fixtures/hypervisor/link";
import guestSnapshots from "../fixtures/hypervisor/server/guest_snapshots.json";
import linkChanged from "../fixtures/hypervisor/server/link_changed.json";
import linkWaiting from "../fixtures/hypervisor/server/link_waiting.json";

const HOST = { id: "h1", friendly_name: "db-01" };
let link;
let picker;

const show = (props = {}) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<ToastProvider>
				<MemoryRouter>
					<ConfirmProvider>
						<HypervisorCard hostId="h1" host={HOST} {...props} />
					</ConfirmProvider>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);

beforeEach(() => {
	vi.clearAllMocks();
	access.manage = true;
	link = linkedTo();
	picker = { total: 2, guests: CANDIDATES };
	dashboardAPI.getHostFilterOptions.mockResolvedValue({
		data: {
			hypervisors: [
				{ node_host_id: "node-1", node_name: "pve1", platform: "proxmox" },
			],
		},
	});
	api.get.mockImplementation((url) =>
		Promise.resolve({ data: url === "/hypervisor-guests" ? picker : link }),
	);
	api.put.mockResolvedValue({ data: {} });
	api.post.mockResolvedValue({ data: {} });
	api.delete.mockResolvedValue({ data: {} });
});

describe("HypervisorCard", () => {
	it("shows the hypervisor, the guest and how the link was made", async () => {
		show();
		expect(await screen.findByRole("link", { name: "pve1" })).toHaveAttribute(
			"href",
			"/hosts/node-1?tab=guests",
		);
		expect(screen.getByText(/Proxmox VE, cluster office/)).toBeInTheDocument();
		expect(screen.getByText("VM 104")).toBeInTheDocument();
		expect(screen.getByText("Running")).toBeInTheDocument();
		expect(screen.getByText(/the UUIDs match/)).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Detect again" }),
		).not.toBeInTheDocument();
	});

	it("offers to verify a link that is not verified yet", async () => {
		link = linkedTo({ can_verify: true, can_confirm: true });
		show();
		expect(await screen.findByRole("button", { name: "Verify" })).toBeEnabled();
	});

	it("shows a guest name as text", async () => {
		link = linkedTo({ guest: { ...GUEST, name: "<img src=x onerror=a>" } });
		const { container } = show();
		expect(await screen.findByText("<img src=x onerror=a>")).toBeVisible();
		expect(container.querySelector("img")).toBeNull();
	});

	it("does not call an unlinked physical machine a fault", async () => {
		link = NONE;
		show();
		expect(
			await screen.findByText(/This is normal for a physical machine/),
		).toBeInTheDocument();
	});

	it("stays away when there are no hypervisors at all", async () => {
		link = NONE;
		dashboardAPI.getHostFilterOptions.mockResolvedValue({
			data: { hypervisors: [] },
		});
		const seen = [];
		const { container } = show();
		const observer = new MutationObserver(() =>
			seen.push(container.textContent),
		);
		observer.observe(container, { childList: true, subtree: true });
		await waitFor(() => expect(api.get).toHaveBeenCalled());
		await new Promise((resolve) => setTimeout(resolve, 50));
		observer.disconnect();
		expect(seen.join("")).not.toMatch(/Linked hypervisor|Loading/);
		expect(container.textContent).not.toMatch(/Linked hypervisor|Loading/);
	});

	it("does not claim success when detecting finds nothing better", async () => {
		link = linkChanged;
		show();
		fireEvent.click(
			await screen.findByRole("button", { name: "Detect again" }),
		);
		expect(await screen.findByText(/No better match found/)).toBeVisible();
	});

	it.each([
		[
			"changed",
			linkedTo({ problem: "changed" }),
			/linked to db-01 has changed/,
		],
		[
			"at odds with what matches",
			linkedTo({ problem: "mismatch", method: "manual" }),
			/db-01 matches another guest, not the one it is linked to/,
		],
		["gone", linkedTo({ problem: "gone" }), /VMID 104 is no longer on pve1/],
		[
			"waiting for a guest that no node lists",
			linkWaiting,
			/no longer finds the guest that db-01 was linked to/,
		],
	])(
		"explains a link that is %s and offers a way out",
		async (_n, data, text) => {
			link = data;
			show();
			expect(await screen.findByText(text)).toBeInTheDocument();
			expect(
				screen.getByRole("button", { name: "Detect again" }),
			).toBeInTheDocument();
		},
	);

	it.each([
		["has just left its node", linkedTo({ problem: "gone" }), 1],
		["is on no list any more", linkWaiting, 0],
	])(
		"says that the link follows by itself only for a guest that %s",
		async (_n, data, times) => {
			link = data;
			show();
			await screen.findByText(/no longer/);
			expect(
				screen.queryAllByText(
					/finds it there by itself, usually within 15 minutes/,
				),
			).toHaveLength(times);
			expect(
				screen.getByText(
					/Detect again to look for a match, or choose the right guest\./,
				),
			).toBeVisible();
		},
	);

	it("does not show a guest that is gone as running or matching", async () => {
		link = linkedTo({ problem: "gone" });
		show();
		await screen.findByText(/no longer on pve1/);
		expect(screen.queryByText("Running")).toBeNull();
		expect(screen.queryByText(/the UUIDs match/)).toBeNull();
		expect(screen.queryByText(/verified/i)).toBeNull();
	});

	it("lets a person end a link that waits for its guest", async () => {
		link = linkWaiting;
		dashboardAPI.getHostFilterOptions.mockResolvedValue({
			data: { hypervisors: [] },
		});
		show();
		fireEvent.click(await screen.findByRole("button", { name: "Unlink" }));
		const dialog = await screen.findByRole("dialog", {
			name: "Unlink this host",
		});
		expect(dialog).toHaveTextContent(
			"PatchMon will no longer wait for the guest of db-01.",
		);
		expect(screen.queryByText(/normal for a physical machine/)).toBeNull();
		fireEvent.click(within(dialog).getByRole("button", { name: "Unlink" }));
		await waitFor(() => expect(api.delete).toHaveBeenCalledTimes(1));
	});

	it.each([
		["waits for its guest", linkWaiting],
		["is not linked any more", NONE],
	])(
		"still shows the snapshot of a host that %s, so that it can be deleted",
		async (_n, data) => {
			link = data;
			api.get.mockImplementation((url) =>
				Promise.resolve({
					data: url.endsWith("/guest-snapshots")
						? { snapshots: guestSnapshots.snapshots }
						: link,
				}),
			);
			show();
			expect(
				await screen.findByText("PatchMon snapshot of this host"),
			).toBeVisible();
			expect(screen.getByText(guestSnapshots.snapshots[0].name)).toBeVisible();
		},
	);

	it("does not say that a changed guest matches", async () => {
		link = linkedTo({ problem: "changed" });
		show();
		await screen.findByText(/linked to db-01 has changed/);
		expect(screen.queryByText(/the UUIDs match/)).toBeNull();
	});

	it("offers the guests that match and links the chosen one", async () => {
		link = AMBIGUOUS;
		show();
		expect(
			await screen.findByText(/2 guests could be this host/),
		).toHaveTextContent("VM 104 on pve1; Container 131 on pve2");
		fireEvent.click(
			screen.getByRole("button", { name: "Choose a guest to link" }),
		);
		const dialog = await screen.findByRole("dialog", {
			name: "Choose a guest",
		});
		const matches = within(dialog).getByRole("group", {
			name: "Matches this host",
		});
		const submit = within(dialog).getByRole("button", { name: "Link" });
		expect(submit).toBeDisabled();
		fireEvent.click(within(matches).getByRole("radio", { name: /131/ }));
		expect(api.put).not.toHaveBeenCalled();
		fireEvent.click(submit);
		await waitFor(() =>
			expect(api.put).toHaveBeenCalledWith("/hosts/h1/hypervisor-link", {
				guest_id: "guest-131",
			}),
		);
		await waitFor(() =>
			expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
		);
	});

	it("says when another host already holds the only match, and suggests nothing that would fail", async () => {
		link = {
			...AMBIGUOUS,
			candidates: [{ ...CANDIDATES[0], host: { id: "h9", name: "db-old" } }],
		};
		show();
		const holder = await screen.findByRole("link", { name: "db-old" });
		expect(holder).toHaveAttribute("href", "/hosts/h9");
		expect(holder.closest("p")).toHaveTextContent(
			"VM 104 on pve1 matches this host, but it is already linked to db-old.",
		);
		expect(screen.queryByText(/more than one guest/)).toBeNull();
		expect(screen.queryByRole("button", { name: "Detect again" })).toBeNull();
		fireEvent.click(
			screen.getByRole("button", { name: "Choose a guest to link" }),
		);
		expect(
			within(await screen.findByRole("dialog")).queryByRole("group", {
				name: "Matches this host",
			}),
		).toBeNull();
	});

	it("does not name a holder the viewer may not see", async () => {
		link = {
			...AMBIGUOUS,
			candidates: [{ ...CANDIDATES[0], host: { id: "h9" } }],
		};
		show();
		expect(
			await screen.findByText(/already linked to another host/),
		).toBeVisible();
	});

	it("says when one free guest matches two hosts, and lets it be chosen", async () => {
		link = { ...AMBIGUOUS, candidates: [CANDIDATES[0]] };
		show();
		expect(
			await screen.findByText(
				/VM 104 on pve1 matches this host, but it matches another host too/,
			),
		).toBeVisible();
		expect(
			screen.getByRole("button", { name: "Choose a guest to link" }),
		).toBeEnabled();
	});

	it("searches on the server and keeps the refusal on screen", async () => {
		link = UNLINKED;
		api.put.mockRejectedValue({
			response: {
				data: {
					code: "guest_already_linked",
					error: "VMID 104 is already linked to another host.",
				},
			},
		});
		show();
		expect(await screen.findByText(/Someone unlinked this host/)).toBeVisible();
		fireEvent.click(
			screen.getByRole("button", { name: "Choose a guest to link" }),
		);
		const dialog = await screen.findByRole("dialog");
		fireEvent.change(within(dialog).getByRole("searchbox"), {
			target: { value: "104" },
		});
		await waitFor(() =>
			expect(api.get).toHaveBeenCalledWith("/hypervisor-guests", {
				params: { search: "104", host_id: "h1", unlinked: true, limit: 50 },
			}),
		);
		fireEvent.click(await within(dialog).findByRole("radio", { name: /104/ }));
		fireEvent.click(within(dialog).getByRole("button", { name: "Link" }));
		expect(await within(dialog).findByRole("alert")).toHaveTextContent(
			"VMID 104 is already linked to another host.",
		);
	});

	it("unlinks only after a confirmation that says what follows", async () => {
		show();
		fireEvent.click(await screen.findByRole("button", { name: "Unlink" }));
		const dialog = await screen.findByRole("dialog", {
			name: "Unlink this host",
		});
		expect(dialog).toHaveTextContent("will not link it again by itself");
		fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
		expect(api.delete).not.toHaveBeenCalled();
		fireEvent.click(screen.getByRole("button", { name: "Unlink" }));
		fireEvent.click(
			within(await screen.findByRole("dialog")).getByRole("button", {
				name: "Unlink",
			}),
		);
		await waitFor(() =>
			expect(api.delete).toHaveBeenCalledWith("/hosts/h1/hypervisor-link"),
		);
	});

	it("detects again and shows the new link", async () => {
		link = UNLINKED;
		show();
		const button = await screen.findByRole("button", { name: "Detect again" });
		link = linkedTo();
		fireEvent.click(button);
		expect(await screen.findByText("db-01 is linked to VM 104")).toBeVisible();
		expect(api.post).toHaveBeenCalledWith("/hosts/h1/hypervisor-link/detect");
		expect(await screen.findByRole("link", { name: "pve1" })).toBeVisible();
	});

	it("shows no controls to someone who cannot manage hosts", async () => {
		access.manage = false;
		link = AMBIGUOUS;
		show();
		expect(
			await screen.findByText(/Someone who can manage hosts/),
		).toBeInTheDocument();
		expect(screen.queryAllByRole("button")).toHaveLength(0);
	});

	it("says when the hypervisor is offline or its list is old", async () => {
		link = linkedTo({
			node: { ...NODE, online: false, reported_at: "2026-12-01T00:00:00Z" },
		});
		show();
		expect(await screen.findByText("Agent offline")).toBeInTheDocument();
		expect(screen.getByText(/may be out of date/)).toBeInTheDocument();
	});
});
