import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, expect, it, vi } from "vitest";

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ canManagePatching: () => true }),
	useAuthOptional: () => null,
}));
vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	default: { get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() },
	dashboardAPI: { getHostFilterOptions: vi.fn() },
}));

import HostPolicyTab from "../../components/host/HostPolicyTab";
import HostSnapshots from "../../components/host/HostSnapshots";
import OpenSnapshotsWarning from "../../components/host/OpenSnapshotsWarning";
import { SnapshotDetails } from "../../components/patching/RunSteps";
import { ConfirmProvider } from "../../contexts/ConfirmContext";
import { ToastProvider } from "../../contexts/ToastContext";
import DeleteConfirmationModal from "../../pages/hostdetail/DeleteConfirmationModal";
import api, { dashboardAPI } from "../../utils/api";
import deletedHost from "../fixtures/hypervisor/server/guest_snapshots_of_a_deleted_host.json";

const frozen = deletedHost.snapshots[0];
const newClient = () =>
	new QueryClient({ defaultOptions: { queries: { retry: false } } });
const wrap = (ui, client = newClient()) =>
	render(
		<QueryClientProvider client={client}>
			<ToastProvider>
				<MemoryRouter>
					<ConfirmProvider>{ui}</ConfirmProvider>
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
const dialog = (id, client) =>
	wrap(
		<DeleteConfirmationModal
			isOpen
			host={{ id, friendly_name: "pve1" }}
			onClose={() => {}}
			onConfirm={() => {}}
		/>,
		client,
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

it("says so when it is not known which hosts are nodes, and asks again", async () => {
	dashboardAPI.getHostFilterOptions.mockRejectedValueOnce(new Error("down"));
	dialog("n1");
	expect(
		await screen.findByText(
			"PatchMon could not check whether it has snapshots on this host. They would stay there.",
		),
	).toBeVisible();
	await userEvent.click(screen.getByRole("button", { name: "Try again" }));
	expect(
		await screen.findByText(/has a snapshot of web-02 on this node/),
	).toBeVisible();
	expect(screen.queryByText(/could not check/)).toBeNull();
});

it("names the nodes it could not check before the snapshots it knows", async () => {
	dashboardAPI.getHostFilterOptions.mockResolvedValue({
		data: {
			hypervisors: ["pve1", "pve2"].map((name) => ({
				node_host_id: name,
				node_name: name,
			})),
		},
	});
	api.get.mockImplementation((url) =>
		url.includes("pve2")
			? Promise.reject(new Error("down"))
			: Promise.resolve({ data: deletedHost }),
	);
	wrap(<OpenSnapshotsWarning hostIds={["pve1", "pve2", "h1"]} />);
	await screen.findByText(/could not check/);
	const lines = screen.getAllByRole("listitem").map((li) => li.textContent);
	expect(lines).toHaveLength(2);
	expect(lines[0]).toBe(
		"PatchMon could not check whether it has snapshots on pve2. They would stay there.",
	);
	expect(lines[1]).toMatch(/^PatchMon has a snapshot of web-02 on pve1/);
	expect(screen.getByRole("list")).not.toContainElement(
		screen.getByRole("button", { name: "Try again" }),
	);
});

it.each([
	["fails", new Error("down"), true],
	["is refused to this role", { response: { status: 403, data: {} } }, false],
])(
	"asks again when the dialog opens a second time, and tells when that %s",
	async (_name, error, told) => {
		const client = newClient();
		client.setDefaultOptions({ queries: { retry: false, gcTime: 60000 } });
		const first = dialog("n1", client);
		await screen.findByText(/has a snapshot of web-02/);
		first.unmount();
		let fail;
		api.get.mockReturnValue(
			new Promise((_resolve, reject) => {
				fail = reject;
			}),
		);
		dialog("n1", client);
		expect(await screen.findByText(/Checking whether/)).toBeVisible();
		fail(error);
		await waitFor(() =>
			expect(screen.queryByText(/Checking whether/)).toBeNull(),
		);
		expect(screen.queryAllByText(/could not check whether/)).toHaveLength(
			told ? 1 : 0,
		);
		expect(screen.getByText(/has a snapshot of web-02/)).toBeVisible();
	},
);

it("says that it is still checking", async () => {
	api.get.mockReturnValue(new Promise(() => {}));
	dialog("n1");
	expect(
		await screen.findByText(/Checking whether PatchMon has snapshots there/),
	).toBeVisible();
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

it("offers no confirmation when the server does not say what it knows", () => {
	details({ thawed: undefined });
	expect(screen.queryByRole("button", { name: NAME })).toBeNull();
});

it("shows why the server refused the confirmation", async () => {
	api.post.mockRejectedValue({
		response: { status: 409, data: { error: "There is nothing to confirm" } },
	});
	details({});
	await userEvent.click(screen.getByRole("button", { name: NAME }));
	await screen.findByRole("dialog");
	await userEvent.click(screen.getAllByRole("button", { name: NAME }).at(-1));
	expect(await screen.findByText(/There is nothing to confirm/)).toBeVisible();
});

const ofNode = () => {
	const client = newClient();
	wrap(<HostSnapshots hostId="n1" ofDeletedHosts />, client);
	return client;
};

it("says when the snapshots of a host could not be loaded", async () => {
	api.get.mockRejectedValue({
		response: { status: 503, data: { error: "Busy" } },
	});
	ofNode();
	expect(
		await screen.findByText(
			/Could not load the snapshots of deleted hosts\. Busy\./,
		),
	).toBeVisible();
	expect(screen.getByRole("button", { name: "Try again" })).toBeVisible();
});

it("leaves the snapshots out for a role that may not see them", async () => {
	api.get.mockRejectedValue({ response: { status: 403, data: {} } });
	ofNode();
	await waitFor(() => expect(api.get).toHaveBeenCalled());
	await new Promise((done) => setTimeout(done, 20));
	expect(screen.queryByText(/Could not/)).toBeNull();
});

it("keeps the snapshots after a failed refresh, but takes no word for them", async () => {
	const present = {
		...frozen,
		id: "s2",
		name: "patchmon-2",
		state: "present",
		stuck_code: null,
	};
	api.get.mockResolvedValue({
		data: { snapshots: [frozen, present], open_on_node: [] },
	});
	const client = ofNode();
	expect(await screen.findByRole("button", { name: NAME })).toBeVisible();
	api.get.mockRejectedValue(new Error("down"));
	await client.refetchQueries();
	expect(
		await screen.findByText(/Could not refresh the snapshots of deleted hosts/),
	).toBeVisible();
	expect(screen.queryByRole("button", { name: NAME })).toBeNull();
	await userEvent.click(
		screen.getByRole("button", { name: "Delete snapshot patchmon-2" }),
	);
	expect(await screen.findByRole("dialog")).toHaveTextContent(
		/could not load the present state of this snapshot/,
	);
});

it("does not let a host look ready when the check failed", async () => {
	api.get.mockImplementation((url) =>
		Promise.resolve({
			data: url.includes("policy")
				? { actions: [{ phase: "pre", kind: "guest_snapshot" }] }
				: {},
		}),
	);
	api.post.mockRejectedValueOnce({
		response: { status: 503, data: { error: "Busy" } },
	});
	api.post.mockResolvedValue({ data: { total: 0, hosts: [] } });
	wrap(<HostPolicyTab hostId="h1" osType="debian" />);
	expect(
		await screen.findByText(
			"PatchMon could not check whether this host is ready for a snapshot",
		),
	).toBeVisible();
	await userEvent.click(screen.getByRole("button", { name: "Try again" }));
	await waitFor(() =>
		expect(screen.queryByText(/could not check whether/)).toBeNull(),
	);
});
