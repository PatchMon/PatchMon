import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import UsersTab from "../../components/settings/UsersTab";
import { adminUsersAPI } from "../../utils/api";

const confirm = vi.fn();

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
		calendarAPI: { userFeedCount: () => Promise.resolve({ feeds: 0 }) },
	};
});
vi.mock("../../utils/api", () => ({
	adminUsersAPI: {
		list: vi.fn(),
		update: vi.fn(),
		createdTokens: vi.fn(),
	},
	permissionsAPI: {
		getRoles: vi.fn(() =>
			Promise.resolve({
				data: [
					{ role: "admin", can_manage_users: true },
					{ role: "user", can_view_hosts: true },
				],
			}),
		),
	},
	settingsAPI: { get: vi.fn(() => Promise.resolve({ data: {} })) },
	formatDateOnly: () => "2026-01-01",
}));

const renderTab = () => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<MemoryRouter>
				<UsersTab />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

const save = async ({ deactivate }) => {
	const [edit] = await screen.findAllByRole("button", { name: "Edit alice" });
	fireEvent.click(edit);
	await screen.findByRole("button", { name: "Save changes" });
	if (deactivate) {
		fireEvent.click(screen.getByRole("switch", { name: "Account active" }));
	}
	fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
};

describe("disabling a user who created API tokens", () => {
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
	});

	it("warns with the tokens and does not save when cancelled", async () => {
		adminUsersAPI.createdTokens.mockResolvedValue({
			data: {
				tokens: [
					{ id: "t1", name: "Homepage", integration_type: "gethomepage" },
					{ id: "t2", name: "CI" },
				],
			},
		});
		confirm.mockResolvedValue(false);
		renderTab();
		await save({ deactivate: true });
		await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1));
		expect(adminUsersAPI.createdTokens).toHaveBeenCalledWith("alice");
		const opts = confirm.mock.calls[0][0];
		expect(opts.message).toBe(
			"alice created 2 active API tokens: Homepage (gethomepage), CI.",
		);
		expect(opts.warning).toMatch(/keep working/);
		expect(adminUsersAPI.update).not.toHaveBeenCalled();
	});

	it("saves after the admin confirms", async () => {
		adminUsersAPI.createdTokens.mockResolvedValue({
			data: { tokens: [{ id: "t1", name: "Homepage" }] },
		});
		confirm.mockResolvedValue(true);
		renderTab();
		await save({ deactivate: true });
		await waitFor(() => expect(adminUsersAPI.update).toHaveBeenCalledTimes(1));
		expect(adminUsersAPI.update.mock.calls[0][1].is_active).toBe(false);
	});

	it("does not ask when the user created no tokens", async () => {
		adminUsersAPI.createdTokens.mockResolvedValue({ data: { tokens: [] } });
		renderTab();
		await save({ deactivate: true });
		await waitFor(() => expect(adminUsersAPI.update).toHaveBeenCalledTimes(1));
		expect(confirm).not.toHaveBeenCalled();
	});

	it("still warns when the token check fails", async () => {
		adminUsersAPI.createdTokens.mockRejectedValue(new Error("boom"));
		confirm.mockResolvedValue(false);
		renderTab();
		await save({ deactivate: true });
		await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1));
		expect(confirm.mock.calls[0][0].message).toMatch(/Could not check/);
		expect(adminUsersAPI.update).not.toHaveBeenCalled();
	});

	it("does not check tokens for an edit that keeps the user active", async () => {
		renderTab();
		await save({ deactivate: false });
		await waitFor(() => expect(adminUsersAPI.update).toHaveBeenCalledTimes(1));
		expect(adminUsersAPI.createdTokens).not.toHaveBeenCalled();
	});
});
