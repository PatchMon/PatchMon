import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

const api = vi.hoisted(() => ({ getRoles: vi.fn(), updateRole: vi.fn() }));

vi.mock("../../utils/api", () => ({ default: {}, permissionsAPI: api }));
vi.mock("../../utils/calendarApi", async (orig) => ({
	...(await orig()),
	calendarAPI: {
		roleFeedCount: () => Promise.resolve({ feeds: 0, users: 0 }),
	},
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ refreshPermissions: vi.fn() }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({ useConfirm: () => vi.fn() }));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));

import RolesTab from "../../components/settings/RolesTab";
import { PERMISSION_GROUPS } from "../../constants/permissionGroups";

beforeEach(() => {
	vi.clearAllMocks();
	vi.stubGlobal(
		"fetch",
		vi.fn(() => Promise.resolve({ ok: false })),
	);
	api.updateRole.mockResolvedValue({ data: {} });
	api.getRoles.mockResolvedValue({
		data: [{ role: "ops", can_view_hosts: true }],
	});
	render(
		<QueryClientProvider client={new QueryClient()}>
			<RolesTab />
		</QueryClientProvider>,
	);
});
afterEach(() => vi.unstubAllGlobals());

it("puts every description in the matrix behind a labelled info button", async () => {
	await screen.findByTitle("Edit role permissions");
	const entries = PERMISSION_GROUPS.flatMap((group) => [
		{ name: group.name, description: group.description },
		...group.permissions.map((p) => ({
			name: p.label,
			description: p.description,
		})),
	]);
	expect(screen.getAllByLabelText(/^About /)).toHaveLength(entries.length);
	for (const { name, description } of entries) {
		expect(screen.queryByText(description)).toBeNull();
		const info = screen.getByLabelText(`About ${name}`);
		fireEvent.focus(info);
		expect(screen.getByRole("tooltip")).toHaveTextContent(description);
		fireEvent.blur(info);
	}
});

it("saves an omitted can_use_support as on, not as revoked", async () => {
	fireEvent.click(await screen.findByTitle("Edit role permissions"));
	expect(document.getElementById("ops-can_use_support")).toHaveAttribute(
		"aria-pressed",
		"true",
	);
	fireEvent.click(screen.getByText("Save", { selector: "button" }));
	await waitFor(() =>
		expect(api.updateRole).toHaveBeenCalledWith(
			"ops",
			expect.objectContaining({ can_use_support: true, can_view_hosts: true }),
		),
	);
});

it("starts the new-role form with Use Support on and nothing else", async () => {
	await screen.findByTitle("Edit role permissions");
	act(() => {
		window.dispatchEvent(new CustomEvent("openAddRoleModal"));
	});
	expect(document.getElementById("add-role-can_use_support")).toHaveAttribute(
		"aria-pressed",
		"true",
	);
	expect(document.getElementById("add-role-can_view_hosts")).toHaveAttribute(
		"aria-pressed",
		"false",
	);
});

it.each([null, "Read Only"])(
	"sends can_use_support explicitly when a role is created, preset %s",
	async (preset) => {
		await screen.findByTitle("Edit role permissions");
		act(() => {
			window.dispatchEvent(new CustomEvent("openAddRoleModal"));
		});
		if (preset)
			fireEvent.click(screen.getByText(preset, { selector: "button" }));
		fireEvent.change(screen.getByLabelText("Role Name"), {
			target: { value: "helpdesk" },
		});
		fireEvent.click(screen.getByText("Create Role", { selector: "button" }));
		await waitFor(() =>
			expect(api.updateRole).toHaveBeenCalledWith(
				"helpdesk",
				expect.objectContaining({ can_use_support: true }),
			),
		);
	},
);

it("shows Manage billing in the table and sends it from the role editor", async () => {
	fireEvent.click(await screen.findByTitle("Edit role permissions"));
	expect(screen.getAllByText("Manage billing").length).toBeGreaterThan(1);
	const toggle = document.getElementById("ops-can_manage_billing");
	expect(toggle).toHaveAttribute("aria-pressed", "false");
	fireEvent.click(toggle);
	fireEvent.click(screen.getByText("Save", { selector: "button" }));
	await waitFor(() =>
		expect(api.updateRole).toHaveBeenCalledWith(
			"ops",
			expect.objectContaining({ can_manage_billing: true }),
		),
	);
});

it("offers Manage billing, off, in the Add Role dialog", async () => {
	await screen.findByTitle("Edit role permissions");
	act(() => {
		window.dispatchEvent(new CustomEvent("openAddRoleModal"));
	});
	expect(
		document.getElementById("add-role-can_manage_billing"),
	).toHaveAttribute("aria-pressed", "false");
});
