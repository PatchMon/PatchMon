import { act, screen, waitFor, within } from "@testing-library/react";
import {
	afterEach,
	beforeAll,
	beforeEach,
	describe,
	expect,
	it,
	vi,
} from "vitest";
import { copyText } from "../../utils/clipboard";
import { pageLoaders } from "../../utils/routePrefetch";
import { openApp } from "./mspApp";
import { createMspServer } from "./mspServer";

vi.mock("../../utils/clipboard", () => ({ copyText: vi.fn(async () => true) }));
vi.mock("canvas-confetti", () => ({ default: vi.fn() }));
vi.mock("react-chartjs-2", () => ({
	Bar: () => null,
	Doughnut: () => null,
	Line: () => null,
	Pie: () => null,
}));

const STAFF = {
	id: "u-staff",
	username: "morgan",
	email: "morgan@provider.example",
	role: "admin",
	accepted_release_notes_versions: [],
};
const ALL = {
	can_view_hosts: true,
	can_manage_hosts: true,
	can_view_users: true,
	can_manage_users: true,
};
const USERS = [
	{ ...STAFF, is_active: true },
	{
		id: "u-sam",
		username: "sam",
		email: "sam@coastline.example",
		role: "patchmon_msp_client",
		is_active: true,
	},
	{
		id: "u-kit",
		username: "kit",
		email: "kit@provider.example",
		role: "readonly",
		is_active: true,
	},
];
const ROLES = [
	{ role: "superadmin", can_view_hosts: true },
	{ role: "admin", can_view_hosts: true },
	{
		role: "host_manager",
		can_view_dashboard: true,
		can_view_hosts: true,
		can_manage_hosts: true,
		can_manage_patching: true,
	},
	{ role: "auditor", can_view_reports: true },
];
const GROUPS = [
	{ id: "g1", name: "Coastline servers", color: "#111111" },
	{ id: "g2", name: "Brightwell servers", color: "#222222" },
	{ id: "g3", name: "Test machines", color: "#333333" },
];

const clientsAnswer = (over = {}) => ({
	clients: [
		{
			id: "c1",
			name: "Coastline Cars",
			host_groups: [{ id: "g1", name: "Coastline servers" }],
			host_count: 20,
			user_count: 1,
		},
		{
			id: "c2",
			name: "Brightwell School",
			host_groups: [{ id: "g2", name: "Brightwell servers" }],
			host_count: 88,
			user_count: 0,
		},
	],
	conflicts: [],
	logins: { state: "ready", message: "" },
	...over,
});

const SAM_ENTRY = {
	user_id: "u-sam",
	client_id: "c1",
	client_name: "Coastline Cars",
	role: "host_manager",
};
const createStaffServer = ({
	permissions = ALL,
	modules = { msp: "active" },
	clients = clientsAnswer(),
	clientUsers = [SAM_ENTRY],
	users = USERS,
	writes = {},
	more = {},
} = {}) => {
	const sent = [];
	const reads = {
		"GET /version/current": { version: "2.2.0" },
		"GET /release-notes/2.2.0": { exists: false },
		"GET /community/links": { links: [] },
		"GET /ws/status/summary": { connected: 1 },
		"GET /settings": {},
		"GET /mcp/status": { configured: false },
		"GET /license/entitlements": { modules },
		"GET /permissions/roles": ROLES,
		"GET /auth/admin/users": { data: users },
		"GET /host-groups": GROUPS,
		"GET /msp/clients": clients,
		"GET /msp/client-users": { users: clientUsers },
		...more,
	};
	const server = createMspServer({
		user: STAFF,
		permissions,
		answer: (route, body) => {
			if (route in writes) {
				sent.push([route, body]);
				return writes[route];
			}
			if (/^(POST|PUT|DELETE) \/msp\//.test(route)) {
				sent.push([route, body]);
				return { status: 200, data: {} };
			}
			return route in reads && { status: 200, data: reads[route] };
		},
	});
	return { server, sent };
};

const _row = async (name) =>
	(await screen.findAllByText(name))
		.map((element) => element.closest("tr"))
		.find(Boolean);
const dialog = () => within(document.querySelector('[role="dialog"]'));

beforeAll(() =>
	Promise.all([pageLoaders.SettingsHostGroups(), pageLoaders.OidcSettings()]),
);
beforeEach(() => {
	copyText.mockClear();
});
afterEach(() => {
	vi.unstubAllGlobals();
});

describe("Host Groups page", () => {
	it("shows the client of each host group", async () => {
		const { server } = createStaffServer();
		openApp(server, "/settings/host-groups");
		await waitFor(() =>
			expect(
				screen.getAllByText("Coastline servers").at(-1).closest("tr"),
			).toHaveTextContent("Coastline Cars"),
		);
		expect(
			screen.getAllByText("Test machines").at(-1).closest("tr"),
		).toHaveTextContent("None");
	});
});

describe("deleting a host group", () => {
	const askDelete = async (group, options) => {
		const { server } = createStaffServer(options);
		openApp(server, "/settings/host-groups");
		await screen.findAllByText(group.name);
		await waitFor(() => expect(server.calls).toContain("GET /msp/clients"));
		act(() => {
			window.dispatchEvent(
				new CustomEvent("openDeleteHostGroupModal", { detail: group }),
			);
		});
		await screen.findByRole("dialog", { name: "Delete Host Group" });
	};

	it("says what happens when it belongs to a client", async () => {
		await askDelete(GROUPS[0]);
		expect(
			await dialog().findByText(
				"This group belongs to Coastline Cars. Its hosts disappear for this client, and hosts that another client shares become visible to that client.",
			),
		).toBeVisible();
	});

	it("says nothing about a group without a client", async () => {
		await askDelete(GROUPS[2]);
		await act(async () => {
			await new Promise((done) => setTimeout(done, 50));
		});
		expect(dialog().queryByText(/belongs to/)).toBeNull();
	});
});
