import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, expect, it, vi } from "vitest";

vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() },
	dashboardAPI: { getHostFilterOptions: vi.fn() },
}));

import { SnapshotDetails } from "../../components/patching/RunSteps";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import DeleteConfirmationModal from "../../pages/hostdetail/DeleteConfirmationModal";
import api, { dashboardAPI } from "../../utils/api";
import deletedHost from "../fixtures/hypervisor/server/guest_snapshots_of_a_deleted_host.json";

const frozen = deletedHost.snapshots[0];
const wrap = (ui) =>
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
const dialog = (id) =>
	wrap(
		<DeleteConfirmationModal
			isOpen
			host={{ id, friendly_name: "pve1" }}
			onClose={() => {}}
			onConfirm={() => {}}
		/>,
	);

beforeEach(() => {
	vi.clearAllMocks();
	dashboardAPI.getHostFilterOptions.mockResolvedValue({
		data: { hypervisors: [{ node_host_id: "n1", node_name: "pve1" }] },
	});
	api.get.mockResolvedValue({ data: deletedHost });
	api.post.mockResolvedValue({ data: { id: frozen.id } });
});

it("warns about snapshots that stay on a deleted node", async () => {
	dialog("n1");
	expect(
		await screen.findByText(
			"PatchMon has a snapshot of web-02 on this node. It stays there and has to be deleted by hand.",
		),
	).toBeVisible();
	expect(screen.getByRole("button", { name: "Delete Host" })).toBeEnabled();
});

it("says when the check failed", async () => {
	api.get.mockRejectedValue(new Error("down"));
	dialog("n1");
	expect(await screen.findByText(/could not check whether/)).toBeVisible();
});

it("asks nothing for a host that is no node", async () => {
	dialog("h1");
	await waitFor(() =>
		expect(dashboardAPI.getHostFilterOptions).toHaveBeenCalled(),
	);
	expect(api.get).not.toHaveBeenCalled();
	expect(screen.queryByRole("alert")).toBeNull();
});

const details = (changes, canManage = true) =>
	wrap(
		<SnapshotDetails
			snapshot={{ ...frozen, ...changes }}
			canManage={canManage}
			onDelete={() => {}}
		/>,
	);
const NAME = "The guest is running again";

it("takes a person's word that the guest runs again, after asking", async () => {
	details({});
	await userEvent.click(screen.getByRole("button", { name: NAME }));
	expect(api.post).not.toHaveBeenCalled();
	const ask = await screen.findByRole("dialog");
	expect(ask).toHaveTextContent(/web-02 can write to its disks/);
	await userEvent.click(screen.getAllByRole("button", { name: NAME }).at(-1));
	await waitFor(() =>
		expect(api.post).toHaveBeenCalledWith(
			`/guest-snapshots/${frozen.id}/confirm-thawed`,
		),
	);
});

it.each([
	["the node says it is still frozen", { thawed: false }, true],
	["the guest is locked", { stuck_code: "guest_locked" }, true],
	["the record is closed", { state: "missing" }, true],
	["the permission is missing", {}, false],
])("offers no such button when %s", (_name, changes, canManage) => {
	details(changes, canManage);
	expect(screen.queryByRole("button", { name: NAME })).toBeNull();
});
