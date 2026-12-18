import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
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
		unlinkOidc: vi.fn(),
		unlinkPortal: vi.fn(),
	},
	permissionsAPI: {
		getRoles: vi.fn(() =>
			Promise.resolve({
				data: [
					{ role: "superadmin", can_manage_users: true },
					{ role: "admin", can_manage_users: true },
					{ role: "user", can_view_hosts: true },
				],
			}),
		),
	},
	settingsAPI: { get: vi.fn(() => Promise.resolve({ data: {} })) },
	formatDateOnly: () => "2026-01-01",
}));

const BUTTON = "Unlink client portal sign-in";

const user = (overrides) => ({
	id: "alice",
	username: "alice",
	email: "a@x.test",
	role: "user",
	is_active: true,
	created_at: "2026-01-01T00:00:00Z",
	portal_linked: true,
	...overrides,
});

const openEditor = async (users, name = "alice") => {
	adminUsersAPI.list.mockResolvedValue({ data: { data: users } });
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
	const [edit] = await screen.findAllByRole("button", { name: `Edit ${name}` });
	fireEvent.click(edit);
	await screen.findByRole("button", { name: "Save changes" });
};

describe("unlinking a user's client portal sign-in", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		mocks.me = { id: "me", role: "superadmin", has_password: true };
	});

	it("asks first, then unlinks and hides the section", async () => {
		mocks.confirm.mockResolvedValue(true);
		adminUsersAPI.unlinkPortal.mockResolvedValue({
			data: { message: "Client portal sign-in unlinked" },
		});
		await openEditor([user()]);
		expect(screen.getByText("Client portal sign-in")).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: BUTTON }));
		await waitFor(() =>
			expect(adminUsersAPI.unlinkPortal).toHaveBeenCalledWith("alice"),
		);
		const opts = mocks.confirm.mock.calls[0][0];
		expect(opts.title).toBe("Unlink client portal sign-in");
		expect(opts.confirmLabel).toBe("Unlink client portal sign-in");
		expect(opts.message).toMatch(
			/signs them out everywhere and removes their remembered devices, AI assistant connections and calendar feeds\./,
		);
		expect(opts.warning).toMatch(/Ask the user to sign in straight after/);
		await waitFor(() =>
			expect(mocks.toast.success).toHaveBeenCalledWith(
				'Client portal sign-in unlinked from "alice"',
			),
		);
		await waitFor(() =>
			expect(screen.queryByRole("button", { name: BUTTON })).toBeNull(),
		);
	});

	it("does nothing when the superadmin cancels", async () => {
		mocks.confirm.mockResolvedValue(false);
		await openEditor([user()]);
		fireEvent.click(screen.getByRole("button", { name: BUTTON }));
		await waitFor(() => expect(mocks.confirm).toHaveBeenCalledTimes(1));
		expect(adminUsersAPI.unlinkPortal).not.toHaveBeenCalled();
	});

	it("shows the server's refusal", async () => {
		mocks.confirm.mockResolvedValue(true);
		adminUsersAPI.unlinkPortal.mockRejectedValue(
			Object.assign(new Error("403"), {
				response: {
					status: 403,
					data: {
						error: "Only a superadmin can unlink a client portal sign-in",
					},
				},
			}),
		);
		await openEditor([user()]);
		fireEvent.click(screen.getByRole("button", { name: BUTTON }));
		await waitFor(() =>
			expect(mocks.toast.error).toHaveBeenCalledWith(
				"Only a superadmin can unlink a client portal sign-in",
			),
		);
		expect(screen.getByRole("button", { name: BUTTON })).toBeInTheDocument();
	});

	it("is not offered for a user without a client portal sign-in", async () => {
		await openEditor([user({ portal_linked: false })]);
		expect(screen.queryByText("Client portal sign-in")).toBeNull();
		expect(screen.queryByRole("button", { name: BUTTON })).toBeNull();
	});

	it("is not offered to an admin who is not a superadmin", async () => {
		mocks.me = { id: "me", role: "admin", has_password: true };
		await openEditor([user()]);
		expect(screen.queryByRole("button", { name: BUTTON })).toBeNull();
	});

	it("is not offered on the superadmin's own account", async () => {
		await openEditor(
			[user({ id: "me", username: "me", role: "superadmin" })],
			"me",
		);
		expect(screen.queryByRole("button", { name: BUTTON })).toBeNull();
	});

	it("sits beside the SSO unlink for a user linked both ways", async () => {
		await openEditor([user({ oidc_linked: true, oidc_provider: "Keycloak" })]);
		expect(
			screen.getByRole("button", { name: "Unlink SSO identity" }),
		).toBeInTheDocument();
		expect(screen.getByRole("button", { name: BUTTON })).toBeInTheDocument();
	});
});
