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
import UsersTab from "../../components/settings/UsersTab";
import { adminUsersAPI } from "../../utils/api";

const mocks = vi.hoisted(() => ({
	confirm: vi.fn(),
	toast: { success: vi.fn(), error: vi.fn() },
	me: { id: "me", role: "superadmin", has_password: true },
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ user: mocks.me }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => mocks.confirm,
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: {} }),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => mocks.toast,
}));
vi.mock("../../utils/api", () => ({
	adminUsersAPI: {
		list: vi.fn(),
		unlinkDiscord: vi.fn(),
	},
	permissionsAPI: {
		getRoles: vi.fn(() =>
			Promise.resolve({
				data: [
					{ role: "superadmin", can_manage_users: true, can_view_hosts: true },
					{ role: "admin", can_manage_users: true, can_view_hosts: true },
					{ role: "user", can_view_hosts: true },
				],
			}),
		),
	},
	settingsAPI: { get: vi.fn(() => Promise.resolve({ data: {} })) },
	formatDate: (d) => `at ${d}`,
	formatDateOnly: () => "2026-01-01",
}));

const BUTTON = "Unlink Discord";

const user = (overrides) => ({
	id: "alice",
	username: "alice",
	email: "a@x.test",
	role: "user",
	is_active: true,
	created_at: "2026-01-01T00:00:00Z",
	discord_linked: true,
	...overrides,
});

const openEditor = async (target) => {
	adminUsersAPI.list.mockResolvedValue({ data: { data: [target] } });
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
	const [edit] = await screen.findAllByRole("button", {
		name: `Edit ${target.username}`,
	});
	fireEvent.click(edit);
	await screen.findByRole("button", { name: "Save changes" });
	await screen.findByRole("option", { name: "Admin" });
};

describe("unlinking a user's Discord account", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		mocks.me = { id: "me", role: "superadmin", has_password: true };
	});

	it("asks first, then unlinks and removes the section", async () => {
		mocks.confirm.mockResolvedValue(true);
		adminUsersAPI.unlinkDiscord.mockResolvedValue({
			data: { message: "Discord account unlinked" },
		});
		await openEditor(user());
		fireEvent.click(screen.getByRole("button", { name: BUTTON }));
		await waitFor(() =>
			expect(adminUsersAPI.unlinkDiscord).toHaveBeenCalledWith("alice"),
		);
		const opts = mocks.confirm.mock.calls[0][0];
		expect(opts.title).toBe(BUTTON);
		expect(opts.confirmLabel).toBe(BUTTON);
		expect(opts.message).toMatch(/This signs them out everywhere/);
		expect(opts.warning).toBe(
			"If Discord is this user's only way to sign in, use Reset password on their row first.",
		);
		await waitFor(() =>
			expect(mocks.toast.success).toHaveBeenCalledWith(
				'Discord unlinked from "alice"',
			),
		);
		await waitFor(() =>
			expect(screen.queryByText("Discord sign-in")).toBeNull(),
		);
		expect(screen.queryByRole("button", { name: BUTTON })).toBeNull();
	});

	const REFUSAL = "Reset this user's password first, then unlink Discord.";
	const refuseOnlyDiscord = () => {
		mocks.confirm.mockResolvedValue(true);
		adminUsersAPI.unlinkDiscord.mockRejectedValue(
			Object.assign(new Error("409"), {
				response: {
					status: 409,
					data: { error: REFUSAL, code: "no_other_sign_in" },
				},
			}),
		);
	};

	it("leads to the password reset when Discord is the only sign-in, then back", async () => {
		refuseOnlyDiscord();
		await openEditor(user());
		fireEvent.click(screen.getByRole("button", { name: BUTTON }));
		const alert = await screen.findByRole("alert");
		expect(alert).toHaveTextContent(REFUSAL);
		expect(mocks.toast.error).not.toHaveBeenCalled();
		const toReset = within(alert).getByRole("button", {
			name: "Reset password",
		});
		toReset.focus();
		fireEvent.click(toReset);
		const reset = await screen.findByRole("dialog", {
			name: "Reset password for alice",
		});
		fireEvent.click(within(reset).getByRole("button", { name: "Cancel" }));
		expect(
			screen.getByRole("dialog", { name: "Edit alice" }),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: BUTTON })).toHaveFocus();
		expect(screen.queryByText(REFUSAL)).toBeNull();
	});

	it("asks to reactivate an inactive user first", async () => {
		refuseOnlyDiscord();
		await openEditor(user({ is_active: false }));
		fireEvent.click(screen.getByRole("button", { name: BUTTON }));
		const alert = await screen.findByRole("alert");
		expect(alert).toHaveTextContent(/turn on Account active and save first/);
		expect(within(alert).queryByRole("button")).toBeNull();
	});

	it("does nothing when the admin cancels", async () => {
		mocks.confirm.mockResolvedValue(false);
		await openEditor(user());
		fireEvent.click(screen.getByRole("button", { name: BUTTON }));
		await waitFor(() => expect(mocks.confirm).toHaveBeenCalledTimes(1));
		expect(adminUsersAPI.unlinkDiscord).not.toHaveBeenCalled();
	});

	it("shows the server's refusal", async () => {
		const error = "User is not linked to a Discord account";
		mocks.confirm.mockResolvedValue(true);
		adminUsersAPI.unlinkDiscord.mockRejectedValue(
			Object.assign(new Error("400"), {
				response: { status: 400, data: { error } },
			}),
		);
		await openEditor(user());
		fireEvent.click(screen.getByRole("button", { name: BUTTON }));
		await waitFor(() => expect(mocks.toast.error).toHaveBeenCalledWith(error));
		expect(screen.getByRole("button", { name: BUTTON })).toBeInTheDocument();
	});

	it.each([
		["a superadmin on another superadmin", "superadmin", "superadmin", true],
		["an admin on a user", "admin", "user", true],
		["an admin on another admin", "admin", "admin", false],
		["an admin on a superadmin", "admin", "superadmin", false],
	])("for %s", async (_l, actor, role, offered) => {
		mocks.me = { id: "me", role: actor, has_password: true };
		await openEditor(user({ role }));
		expect(screen.queryAllByRole("button", { name: BUTTON })).toHaveLength(
			offered ? 1 : 0,
		);
	});

	it.each([
		["a user without Discord", { discord_linked: false }],
		["your own account", { id: "me", username: "me", role: "superadmin" }],
	])("is not offered for %s", async (_l, overrides) => {
		await openEditor(user(overrides));
		expect(screen.queryByText("Discord sign-in")).toBeNull();
		expect(screen.queryByRole("button", { name: BUTTON })).toBeNull();
	});
});
