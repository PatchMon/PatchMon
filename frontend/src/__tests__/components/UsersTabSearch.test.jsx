import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import UsersTab from "../../components/settings/UsersTab";
import { adminUsersAPI } from "../../utils/api";

const toast = { success: vi.fn(), error: vi.fn() };
const currentUser = { id: "me", role: "admin", has_password: true };

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ user: currentUser }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => vi.fn(),
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: {} }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => toast,
}));
vi.mock("../../utils/api", () => ({
	adminUsersAPI: {
		list: vi.fn(),
		resetTfa: vi.fn(),
		delete: vi.fn(),
		update: vi.fn(),
		resetPassword: vi.fn(),
	},
	permissionsAPI: {
		getRoles: vi.fn(() =>
			Promise.resolve({
				data: [
					{
						role: "superadmin",
						can_manage_users: true,
						can_manage_superusers: true,
					},
					{ role: "admin", can_manage_users: true, can_view_hosts: true },
					{ role: "user", can_view_hosts: true },
				],
			}),
		),
	},
	settingsAPI: { get: vi.fn(() => Promise.resolve({ data: {} })) },
	formatDateOnly: () => "2026-01-01",
}));

const baseUser = {
	role: "user",
	is_active: true,
	created_at: "2026-01-01T00:00:00Z",
};

const setUsers = (meTfa) =>
	adminUsersAPI.list.mockResolvedValue({
		data: {
			data: [
				{
					...baseUser,
					id: "me",
					username: "me",
					email: "me@x",
					role: "admin",
					tfa_enabled: meTfa,
				},
				{
					...baseUser,
					id: "alice",
					username: "alice",
					email: "a@x",
					tfa_enabled: true,
				},
				{
					...baseUser,
					id: "peer",
					username: "peer",
					email: "p@x",
					role: "admin",
					tfa_enabled: true,
				},
				{
					...baseUser,
					id: "boss",
					username: "boss",
					email: "s@x",
					role: "superadmin",
					tfa_enabled: true,
				},
				{
					...baseUser,
					id: "bob",
					username: "bob",
					email: "b@x",
					tfa_enabled: false,
				},
			],
		},
	});

let lastSearch = "";
const LocationProbe = () => {
	lastSearch = useLocation().search;
	return null;
};

const renderTab = (entry) => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<MemoryRouter initialEntries={[entry]}>
				<UsersTab />
				<LocationProbe />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

describe("UsersTab search", () => {
	beforeEach(() => setUsers(false));

	it("initialises the search box from ?search= and filters the list", async () => {
		renderTab("/settings/users?search=ali");
		const input = await screen.findByRole("textbox", { name: "Search users" });
		expect(input).toHaveValue("ali");
		expect((await screen.findAllByText("alice")).length).toBeGreaterThan(0);
		expect(screen.queryAllByText("bob")).toHaveLength(0);
	});

	it("shows every user without a search parameter", async () => {
		renderTab("/settings/users");
		expect((await screen.findAllByText("bob")).length).toBeGreaterThan(0);
		expect(screen.getByRole("textbox", { name: "Search users" })).toHaveValue(
			"",
		);
	});

	it("writes the typed search back to the URL after the debounce", async () => {
		renderTab("/settings/users");
		const input = await screen.findByRole("textbox", { name: "Search users" });
		vi.useFakeTimers();
		try {
			fireEvent.change(input, { target: { value: "bob" } });
			expect(lastSearch).toBe("");
			await act(async () => {
				vi.advanceTimersByTime(450);
			});
			expect(lastSearch).toBe("?search=bob");
			fireEvent.change(input, { target: { value: "" } });
			await act(async () => {
				vi.advanceTimersByTime(450);
			});
			expect(lastSearch).toBe("");
		} finally {
			vi.useRealTimers();
		}
	});
});
