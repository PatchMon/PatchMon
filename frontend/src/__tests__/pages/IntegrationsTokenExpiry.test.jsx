import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterAll, beforeEach, describe, expect, it, vi } from "vitest";
import Integrations from "../../pages/settings/Integrations";
import api from "../../utils/api";

const toast = vi.hoisted(() => ({
	info: vi.fn(),
	success: vi.fn(),
	error: vi.fn(),
	warning: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		entitlements: { ui: { mac_agents: "unlicensed" } },
		canManageLicense: () => false,
		hasPermission: () => false,
	}),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: { admin_mode: false } }),
}));
vi.mock("../../contexts/ToastContext", () => ({ useToast: () => toast }));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => vi.fn(() => Promise.resolve(true)),
}));
vi.mock("../../utils/api", () => ({
	default: { get: vi.fn(), post: vi.fn(), patch: vi.fn(), delete: vi.fn() },
	dashboardAPI: { getHosts: vi.fn(() => Promise.resolve({ data: [] })) },
	formatDate: (d) => String(d),
	settingsAPI: {
		get: vi.fn(() => Promise.resolve({ data: {} })),
		getServerUrl: vi.fn(() =>
			Promise.resolve({ data: { server_url: "https://pm.example.test" } }),
		),
	},
}));

const zone = process.env.TZ;
afterAll(() => {
	if (zone === undefined) delete process.env.TZ;
	else process.env.TZ = zone;
});

const open = async (button) => {
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter
				initialEntries={["/settings/integrations?tab=auto-enrollment-direct"]}
			>
				<Integrations />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	await screen.findByText("Macs");
	fireEvent.click(screen.getByRole("button", { name: button }));
	return screen.findByLabelText(/expiration date/i);
};

const save = async (method, button) => {
	fireEvent.click(screen.getByRole("button", { name: button }));
	await waitFor(() => expect(method).toHaveBeenCalledTimes(1));
	return method.mock.calls[0][1];
};

describe.each([
	["America/New_York", "2027-06-15T08:30", "2027-01-10T14:05:00.000Z"],
	["Asia/Kolkata", "2027-06-15T18:00", "2027-01-10T03:35:00.000Z"],
])("Integrations token expiry in %s", (name, shown, sent) => {
	beforeEach(() => {
		process.env.TZ = name;
		vi.clearAllMocks();
		const token = {
			id: "t1",
			token_name: "Macs",
			token_key: "key-1",
			is_active: true,
			max_hosts_per_day: 10,
			hosts_created_today: 0,
			expires_at: "2027-06-15T12:30:45Z",
			default_host_group_id: "g1",
			metadata: { integration_type: "direct-host" },
		};
		api.get.mockImplementation((url) =>
			Promise.resolve({
				data:
					url === "/auto-enrollment/tokens"
						? [token]
						: [{ id: "g1", name: "Laptops" }],
			}),
		);
		api.patch.mockResolvedValue({ data: {} });
		api.post.mockResolvedValue({ data: { token: { id: "t2" } } });
	});

	it("shows local time and leaves out an expiry that was not changed", async () => {
		expect(await open("Edit")).toHaveValue(shown);
		expect(await save(api.patch, "Update Credential")).not.toHaveProperty(
			"expires_at",
		);
	});

	it("sends a changed expiry with its time zone", async () => {
		const input = await open("Edit");
		fireEvent.change(input, { target: { value: "2027-01-10T09:05" } });
		const body = await save(api.patch, "Update Credential");
		expect(body.expires_at).toBe(sent);
	});

	it("sends an empty value for a cleared expiry", async () => {
		const input = await open("Edit");
		fireEvent.change(input, { target: { value: "" } });
		const body = await save(api.patch, "Update Credential");
		expect(body.expires_at).toBe("");
	});

	it("creates a token with an expiry in its time zone", async () => {
		const input = await open("New Token");
		fireEvent.change(screen.getByLabelText(/token name/i), {
			target: { value: "New" },
		});
		fireEvent.change(input, { target: { value: "2027-01-10T09:05" } });
		const body = await save(api.post, "Create Token");
		expect(body.expires_at).toBe(sent);
	});

	it("sends an empty value for a cleared default host group, and keeps one that was not changed", async () => {
		await open("Edit");
		await screen.findByRole("option", { name: "Laptops" });
		const group = screen.getByLabelText(/default host group/i);
		expect(group).toHaveValue("g1");
		const kept = await save(api.patch, "Update Credential");
		expect(kept.default_host_group_id).toBe("g1");
		await waitFor(() => expect(group).not.toBeInTheDocument());
		api.patch.mockClear();
		fireEvent.click(screen.getByRole("button", { name: "Edit" }));
		fireEvent.change(await screen.findByLabelText(/default host group/i), {
			target: { value: "" },
		});
		const cleared = await save(api.patch, "Update Credential");
		expect(cleared.default_host_group_id).toBe("");
	});

	it("shows why the server refused the change", async () => {
		api.patch.mockRejectedValue({
			response: { data: { error: "expires_at must be a date" } },
		});
		const input = await open("Edit");
		fireEvent.change(input, { target: { value: "2027-01-10T09:05" } });
		await save(api.patch, "Update Credential");
		await waitFor(() =>
			expect(toast.error).toHaveBeenCalledWith("expires_at must be a date"),
		);
		expect(input).toBeInTheDocument();
	});
});
