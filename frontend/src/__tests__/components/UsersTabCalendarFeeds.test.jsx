import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import UsersTab from "../../components/settings/UsersTab";
import { adminUsersAPI } from "../../utils/api";

const confirm = vi.fn();
const feeds = vi.hoisted(() => ({ userFeedCount: vi.fn() }));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ user: { id: "me", role: "admin", has_password: true } }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => confirm,
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: {} }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));
vi.mock("../../utils/calendarApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		calendarAPI: { userFeedCount: (id) => feeds.userFeedCount(id) },
	};
});
vi.mock("../../utils/api", () => ({
	default: {},
	adminUsersAPI: {
		list: vi.fn(),
		update: vi.fn(),
		createdTokens: vi.fn(() => Promise.resolve({ data: { tokens: [] } })),
	},
	permissionsAPI: {
		getRoles: vi.fn(() =>
			Promise.resolve({
				data: [
					{ role: "admin", can_manage_users: true },
					{
						role: "user",
						can_view_hosts: true,
						can_view_calendar: true,
						can_subscribe_calendar: true,
					},
					{
						role: "viewer",
						can_view_hosts: true,
						can_view_calendar: true,
						can_subscribe_calendar: true,
					},
					{ role: "nocal", can_view_hosts: true, can_view_calendar: true },
				],
			}),
		),
	},
	settingsAPI: { get: vi.fn(() => Promise.resolve({ data: {} })) },
	formatDateOnly: () => "2026-01-01",
}));

const renderTab = () =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<UsersTab />
			</MemoryRouter>
		</QueryClientProvider>,
	);

const edit = async ({ deactivate, role }) => {
	const [button] = await screen.findAllByRole("button", { name: "Edit alice" });
	fireEvent.click(button);
	await screen.findByRole("button", { name: "Save changes" });
	if (deactivate) {
		fireEvent.click(screen.getByRole("switch", { name: "Account active" }));
	}
	if (role) {
		fireEvent.change(screen.getByLabelText("Role"), {
			target: { value: role },
		});
	}
	fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
};

describe("editing a user who has calendar feeds", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		adminUsersAPI.list.mockResolvedValue({
			data: {
				data: [
					{
						id: "alice",
						username: "alice",
						email: "a@x.test",
						role: "user",
						is_active: true,
						created_at: "2026-01-01T00:00:00Z",
					},
				],
			},
		});
		adminUsersAPI.update.mockResolvedValue({ data: {} });
		feeds.userFeedCount.mockResolvedValue({ feeds: 3 });
	});

	it("warns before a deactivation deletes the feeds, and keeps them when cancelled", async () => {
		confirm.mockResolvedValue(false);
		renderTab();
		await edit({ deactivate: true });
		await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1));
		expect(feeds.userFeedCount).toHaveBeenCalledWith("alice");
		expect(confirm.mock.calls[0][0].message).toMatch(
			/^This deletes 3 calendar feeds\./,
		);
		expect(adminUsersAPI.update).not.toHaveBeenCalled();
	});

	it("warns before a move to a role without both calendar permissions", async () => {
		confirm.mockResolvedValue(true);
		renderTab();
		await edit({ role: "nocal" });
		await waitFor(() => expect(adminUsersAPI.update).toHaveBeenCalledTimes(1));
		expect(confirm).toHaveBeenCalledTimes(1);
		expect(adminUsersAPI.update.mock.calls[0][1].role).toBe("nocal");
	});

	it("does not ask for a move to a role that keeps both permissions", async () => {
		renderTab();
		await edit({ role: "viewer" });
		await waitFor(() => expect(adminUsersAPI.update).toHaveBeenCalledTimes(1));
		expect(feeds.userFeedCount).not.toHaveBeenCalled();
		expect(confirm).not.toHaveBeenCalled();
	});

	it("does not ask when the user has no feeds", async () => {
		feeds.userFeedCount.mockResolvedValue({ feeds: 0 });
		renderTab();
		await edit({ deactivate: true });
		await waitFor(() => expect(adminUsersAPI.update).toHaveBeenCalledTimes(1));
		expect(confirm).not.toHaveBeenCalled();
	});
});
