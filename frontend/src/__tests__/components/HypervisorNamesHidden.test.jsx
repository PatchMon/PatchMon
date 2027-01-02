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

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ canManageHosts: () => true }),
}));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() },
	dashboardAPI: { getHostFilterOptions: vi.fn(), getHostOptions: vi.fn() },
}));

import HypervisorDialog from "../../components/host/HypervisorDialog";
import { ChooseHostDialog } from "../../components/host/LinkGuestDialogs";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import api, { dashboardAPI } from "../../utils/api";
import guestAlreadyLinked from "../fixtures/hypervisor/server/guest_already_linked.json";
import guestPicker from "../fixtures/hypervisor/server/guest_picker.json";
import filterOptions from "../fixtures/hypervisor/server/hosts_filter_hypervisors.json";
import linkAmbiguous from "../fixtures/hypervisor/server/link_ambiguous.json";
import linkChanged from "../fixtures/hypervisor/server/link_changed.json";
import linkClaimed from "../fixtures/hypervisor/server/link_claimed.json";
import linkClaimedVerified from "../fixtures/hypervisor/server/link_claimed_verified.json";
import linkGone from "../fixtures/hypervisor/server/link_gone.json";
import linkLinked from "../fixtures/hypervisor/server/link_linked_step_1.json";
import {
	guestWithoutNames,
	linkWithoutNames,
} from "../fixtures/hypervisor/withoutNames";

const EMPTY_WORDS = /\b(null|undefined|NaN)\b|\[object/i;
let link;
let picker;

const show = (ui) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<ToastProvider>
				<MemoryRouter>
					<ConfirmProvider>{ui}</ConfirmProvider>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);

const showCard = () =>
	show(
		<HypervisorDialog
			hostId="h1"
			host={{ id: "h1", friendly_name: "db-01" }}
			onClose={() => {}}
		/>,
	);

const expectClean = () => {
	expect(document.body.textContent).not.toMatch(EMPTY_WORDS);
	for (const el of document.body.querySelectorAll("*")) {
		for (const { name, value } of el.attributes) {
			expect(`${name}=${value}`).not.toMatch(EMPTY_WORDS);
		}
	}
	for (const a of document.body.querySelectorAll("a")) {
		expect(a.textContent.trim()).not.toBe("");
	}
};

beforeEach(() => {
	vi.clearAllMocks();
	picker = guestPicker;
	dashboardAPI.getHostFilterOptions.mockResolvedValue({ data: filterOptions });
	dashboardAPI.getHostOptions.mockResolvedValue({
		data: [{ id: "h7", friendly_name: "test-7", hostname: "test-7" }],
	});
	api.get.mockImplementation((url) =>
		Promise.resolve({ data: url === "/hypervisor-guests" ? picker : link }),
	);
	api.put.mockResolvedValue({ data: {} });
	api.delete.mockResolvedValue({ data: {} });
});

describe("server answers with names", () => {
	it("shows the link and leads to the hypervisor", async () => {
		link = linkLinked;
		showCard();
		expect(await screen.findByRole("link", { name: "pve1" })).toHaveAttribute(
			"href",
			`/hosts/${linkLinked.node.host_id}?tab=guests`,
		);
		expect(screen.getByText("VM 104")).toBeVisible();
		expectClean();
	});

	it("offers only the guest that no other host holds", async () => {
		link = linkAmbiguous;
		showCard();
		expect(
			await screen.findByText(
				/VM 104 on pve1 matches this host, but .+ does too\./,
			),
		).toBeVisible();
		fireEvent.click(
			screen.getByRole("button", { name: "Choose a guest to link" }),
		);
		const matches = await screen.findByRole("group", {
			name: "Matches this host",
		});
		expect(within(matches).getAllByRole("radio")).toHaveLength(1);
		expect(within(matches).getByRole("radio", { name: /104/ })).toBeVisible();
		expectClean();
	});

	it("names the host that holds the only match", async () => {
		const held = linkAmbiguous.candidates[1];
		link = { ...linkAmbiguous, candidates: [held] };
		showCard();
		expect(await screen.findByRole("link", { name: "db-02" })).toHaveAttribute(
			"href",
			`/hosts/${held.host.id}`,
		);
		expectClean();
	});
});

const claimedBy = (rivals) => ({
	...linkClaimed,
	can_verify: false,
	candidates: [linkClaimed.candidates[0], ...rivals],
	candidates_total: 1 + rivals.length,
});

describe("a linked host that another guest matches too", () => {
	it("asks a person to choose, and lets them keep the guest", async () => {
		link = linkClaimed;
		showCard();
		expect(
			await screen.findByText(
				"db-01 is linked to VM 104 on pve1, but VM 131 on pve1 matches it too.",
			),
		).toBeVisible();
		expect(screen.getByRole("link", { name: "pve1" })).toBeVisible();
		expect(screen.queryByRole("button", { name: "Detect again" })).toBeNull();
		expect(screen.getByRole("button", { name: "Unlink" })).toBeEnabled();
		fireEvent.click(
			screen.getByRole("button", { name: "Choose a guest to link" }),
		);
		const matches = await screen.findByRole("group", {
			name: "Matches this host",
		});
		expect(within(matches).getAllByRole("radio")).toHaveLength(2);
		fireEvent.click(within(matches).getByRole("radio", { name: /linked now/ }));
		fireEvent.click(
			within(screen.getByRole("dialog", { name: "Choose a guest" })).getByRole(
				"button",
				{ name: "Link" },
			),
		);
		await waitFor(() =>
			expect(api.put).toHaveBeenCalledWith("/hosts/h1/hypervisor-link", {
				guest_id: linkClaimed.guest.id,
			}),
		);
	});

	it("points to verifying where that is possible", async () => {
		link = { ...linkClaimed, can_verify: true };
		showCard();
		expect(
			await screen.findByText(
				"If VM 104 is the right one, verify the link. If not, choose another guest.",
			),
		).toBeVisible();
		expect(screen.getByRole("button", { name: "Verify" })).toBeEnabled();
		expect(
			screen.queryByRole("button", { name: "Confirm by hand" }),
		).toBeNull();
	});

	it("says how many more guests match than it lists", async () => {
		link = { ...linkClaimed, candidates_total: 2001 };
		showCard();
		expect(
			await screen.findByText(
				"db-01 is linked to VM 104 on pve1, but VM 131 on pve1 and 1999 more match it too.",
			),
		).toBeVisible();
	});

	it("does not offer a rival that another host holds", async () => {
		link = claimedBy([linkAmbiguous.candidates[1]]);
		showCard();
		fireEvent.click(
			await screen.findByRole("button", { name: "Choose a guest to link" }),
		);
		const matches = await screen.findByRole("group", {
			name: "Matches this host",
		});
		expect(within(matches).getAllByRole("radio")).toHaveLength(1);
		expect(within(matches).getByRole("radio", { name: /104/ })).toBeVisible();
	});

	it("shows a proven link as working", async () => {
		link = linkClaimedVerified;
		showCard();
		expect(
			await screen.findByText(
				"VM 131 on pve1 matches this host too. That does not affect this link.",
			),
		).toBeVisible();
		expect(screen.queryByText(/Choose the right one/)).toBeNull();
		expect(screen.queryByRole("button", { name: "Detect again" })).toBeNull();
		fireEvent.click(
			screen.getByRole("button", { name: "Change the linked guest" }),
		);
		await screen.findByRole("dialog", { name: "Choose a guest" });
		expect(
			screen.queryByRole("group", { name: "Matches this host" }),
		).toBeNull();
	});

	it("still makes sense when the other guest is not listed", async () => {
		link = claimedBy([]);
		showCard();
		expect(
			await screen.findByText(
				"db-01 is linked to VM 104 on pve1, but another guest matches it too.",
			),
		).toBeVisible();
	});
});

describe.each(["null", "missing"])("names hidden, sent as %s", (how) => {
	const hidden = (data) => linkWithoutNames(data, how);

	it("shows the link without a name or a link to the hypervisor", async () => {
		link = hidden(linkLinked);
		showCard();
		expect(await screen.findByText("VM 104")).toBeVisible();
		expect(screen.getByText("Proxmox VE")).toBeVisible();
		expect(screen.queryByRole("link")).toBeNull();
		expectClean();
	});

	it("says the list is old without a name", async () => {
		link = hidden(linkLinked);
		link.node.reported_at = "2026-12-01T00:00:00Z";
		showCard();
		expect(
			await screen.findByText(/The hypervisor last sent its guest list/),
		).toBeVisible();
		expectClean();
	});

	it("asks before unlinking without a name", async () => {
		link = hidden(linkLinked);
		showCard();
		fireEvent.click(await screen.findByRole("button", { name: "Unlink" }));
		expect(
			await screen.findByRole("dialog", { name: "Unlink this host" }),
		).toHaveTextContent("db-01 will no longer be shown as VM 104. PatchMon");
		expectClean();
	});

	it.each([
		["gone", linkGone, "VMID 104 is no longer on its hypervisor."],
		["changed", linkChanged, "The guest linked to db-01 has changed."],
	])("explains a link that is %s", async (_name, data, text) => {
		link = hidden(data);
		showCard();
		expect(await screen.findByText(text)).toBeVisible();
		expect(screen.queryByRole("link")).toBeNull();
		expectClean();
	});

	it("lets a person choose between guests without names", async () => {
		link = hidden(linkClaimed);
		showCard();
		expect(
			await screen.findByText(
				"db-01 is linked to VM 104, but VM 131 matches it too.",
			),
		).toBeVisible();
		fireEvent.click(
			screen.getByRole("button", { name: "Choose a guest to link" }),
		);
		const matches = await screen.findByRole("group", {
			name: "Matches this host",
		});
		expect(within(matches).getAllByRole("radio")).toHaveLength(2);
		expectClean();
	});

	it("says only that another host holds the guest", async () => {
		link = hidden({
			...linkAmbiguous,
			candidates: [linkAmbiguous.candidates[1]],
		});
		showCard();
		expect(
			await screen.findByText(
				/VM 131 matches this host, but it is already linked to another host\./,
			),
		).toBeVisible();
		expect(screen.queryByRole("link")).toBeNull();
		expectClean();
	});

	it("still lets a guest be chosen, and keeps the refusal on screen", async () => {
		link = hidden(linkAmbiguous);
		picker = {
			...guestPicker,
			guests: guestPicker.guests.map((g) => guestWithoutNames(g, how)),
		};
		api.put.mockRejectedValue({ response: { data: guestAlreadyLinked } });
		showCard();
		fireEvent.click(
			await screen.findByRole("button", { name: "Choose a guest to link" }),
		);
		const dialog = await screen.findByRole("dialog", {
			name: "Choose a guest",
		});
		expect(
			await within(dialog).findByRole("radio", { name: /VM 131/ }),
		).toBeVisible();
		fireEvent.click(within(dialog).getByRole("radio", { name: /VM 104/ }));
		expectClean();
		fireEvent.click(within(dialog).getByRole("button", { name: "Link" }));
		await waitFor(() =>
			expect(api.put).toHaveBeenCalledWith("/hosts/h1/hypervisor-link", {
				guest_id: linkAmbiguous.candidates[0].id,
			}),
		);
		expect(await within(dialog).findByRole("alert")).toHaveTextContent(
			guestAlreadyLinked.error,
		);
		expectClean();
	});

	it("warns that a host already has a link, without a name", async () => {
		link = hidden(linkLinked);
		show(
			<ChooseHostDialog
				guest={guestWithoutNames(guestPicker.guests[0], how)}
				nodeId="node-1"
				onClose={vi.fn()}
			/>,
		);
		const dialog = await screen.findByRole("dialog", { name: "Link VM 131" });
		expect(dialog).toHaveTextContent("Which PatchMon host is VM 131?");
		fireEvent.click(await within(dialog).findByRole("radio"));
		expect(
			await within(dialog).findByText(
				/This host is already linked to VM 104\. Linking it here/,
			),
		).toBeVisible();
		expectClean();
	});
});
