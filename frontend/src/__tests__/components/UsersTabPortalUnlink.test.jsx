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
	formatDate: (d) => `at ${d}`,
	formatDateOnly: () => "2026-01-01",
}));

const BUTTON = "Unlink client portal sign-in";
const REOPEN = "Reopen client portal sign-in";
const FUTURE = "2999-01-01T00:00:00Z";
const PAST = "2000-01-01T00:00:00Z";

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

	it("asks first, then unlinks and shows the 24-hour window", async () => {
		mocks.confirm.mockResolvedValue(true);
		adminUsersAPI.unlinkPortal.mockResolvedValue({
			data: {
				message: "Client portal sign-in unlinked",
				relink_allowed_until: FUTURE,
			},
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
		expect(opts.message).toMatch(
			/For the next 24 hours, their next sign-in with Continue with your PatchMon account connects it again by email address/,
		);
		expect(opts.message).toMatch(/refused until a superadmin reopens it\.$/);
		expect(opts.warning).toMatch(/Ask the user to sign in straight after/);
		await waitFor(() =>
			expect(mocks.toast.success).toHaveBeenCalledWith(
				'Client portal sign-in unlinked from "alice"',
			),
		);
		expect(
			await screen.findByText(
				`Unlinked. Until at ${FUTURE}, their next sign-in with Continue with your PatchMon account connects it again by email address.`,
			),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: BUTTON })).toBeNull();
		expect(screen.queryByRole("button", { name: REOPEN })).toBeNull();
	});

	it("shows an open window without a button", async () => {
		await openEditor([
			user({ portal_linked: false, portal_relink_allowed_until: FUTURE }),
		]);
		expect(
			screen.getByText(new RegExp(`^Unlinked\\. Until at ${FUTURE}`)),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: BUTTON })).toBeNull();
		expect(screen.queryByRole("button", { name: REOPEN })).toBeNull();
	});

	it("reopens an expired window after asking", async () => {
		mocks.confirm.mockResolvedValue(true);
		adminUsersAPI.unlinkPortal.mockResolvedValue({
			data: {
				message: "Client portal sign-in reopened",
				relink_allowed_until: FUTURE,
			},
		});
		await openEditor([
			user({ portal_linked: false, portal_relink_allowed_until: PAST }),
		]);
		expect(
			screen.getByText(/the 24 hours to connect again have passed/),
		).toBeInTheDocument();
		fireEvent.click(screen.getByRole("button", { name: REOPEN }));
		await waitFor(() =>
			expect(adminUsersAPI.unlinkPortal).toHaveBeenCalledWith("alice"),
		);
		const opts = mocks.confirm.mock.calls[0][0];
		expect(opts.title).toBe(REOPEN);
		expect(opts.confirmLabel).toBe(REOPEN);
		expect(opts.message).toBe(
			'Let "alice" connect their client portal account again? For the next 24 hours, their next sign-in with Continue with your PatchMon account connects it again by email address; if the account has a PatchMon password or two-factor authentication, they confirm the connection once with it. They are not signed out.',
		);
		await waitFor(() =>
			expect(mocks.toast.success).toHaveBeenCalledWith(
				'Client portal sign-in reopened for "alice" for 24 hours',
			),
		);
		expect(
			await screen.findByText(new RegExp(`^Unlinked\\. Until at ${FUTURE}`)),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: REOPEN })).toBeNull();
	});

	it.each([
		["SSO", { oidc_linked: true, oidc_provider: "Keycloak" }, FUTURE],
		["Discord", { discord_linked: true }, PAST],
	])(
		"says an unlinked user who now signs in with %s cannot connect again",
		async (_l, binding, until) => {
			await openEditor([
				user({
					portal_linked: false,
					portal_relink_allowed_until: until,
					...binding,
				}),
			]);
			expect(
				screen.getByText(
					"Unlinked. This user now signs in with SSO or Discord, so sign-in through the client portal is refused while that sign-in is linked.",
				),
			).toBeInTheDocument();
			expect(screen.queryByText(/^Unlinked\. Until/)).toBeNull();
			expect(screen.queryByRole("button", { name: REOPEN })).toBeNull();
		},
	);

	it.each([
		["still open", FUTURE],
		["passed", PAST],
	])(
		"shows the portal as waiting while an SSO relink window is open and the portal window has %s",
		async (_l, portalUntil) => {
			await openEditor([
				user({
					portal_linked: false,
					portal_relink_allowed_until: portalUntil,
					oidc_relink_allowed_until: FUTURE,
				}),
			]);
			expect(
				screen.getByText(
					`Unlinked. Until at ${FUTURE}, this account is waiting to be connected again through SSO, so sign-in through the client portal is refused until then.`,
				),
			).toBeInTheDocument();
			expect(screen.queryByRole("button", { name: REOPEN })).toBeNull();
		},
	);

	it("shows the portal as waiting straight after the SSO identity is unlinked", async () => {
		mocks.confirm.mockResolvedValue(true);
		adminUsersAPI.unlinkOidc.mockResolvedValue({
			data: { message: "SSO identity unlinked", relink_allowed_until: FUTURE },
		});
		await openEditor([
			user({
				portal_linked: false,
				portal_relink_allowed_until: FUTURE,
				oidc_linked: true,
				oidc_provider: "Keycloak",
			}),
		]);
		expect(
			screen.getByText(/now signs in with SSO or Discord/),
		).toBeInTheDocument();
		fireEvent.click(
			screen.getByRole("button", { name: "Unlink SSO identity" }),
		);
		expect(
			await screen.findByText(
				/this account is waiting to be connected again through SSO/,
			),
		).toBeInTheDocument();
	});

	it("ignores an SSO relink window that has passed", async () => {
		await openEditor([
			user({
				portal_linked: false,
				portal_relink_allowed_until: FUTURE,
				oidc_relink_allowed_until: PAST,
			}),
		]);
		expect(
			screen.getByText(
				new RegExp(`^Unlinked\\. Until at ${FUTURE}, their next`),
			),
		).toBeInTheDocument();
	});

	it("does not show the window to an admin who is not a superadmin", async () => {
		mocks.me = { id: "me", role: "admin", has_password: true };
		await openEditor([
			user({ portal_linked: false, portal_relink_allowed_until: PAST }),
		]);
		expect(screen.queryByText("Client portal sign-in")).toBeNull();
		expect(screen.queryByRole("button", { name: REOPEN })).toBeNull();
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

	it("puts the saved email back when the server refuses the edit", async () => {
		const message =
			"This change would leave no active superadmin who can sign in with a PatchMon password, through the client portal or with SSO. Give another superadmin a way in first.";
		adminUsersAPI.update.mockRejectedValue(
			Object.assign(new Error("409"), {
				response: { status: 409, data: { error: message } },
			}),
		);
		await openEditor([user({ role: "superadmin" })]);
		const email = screen.getByLabelText(/^Email/);
		fireEvent.change(email, { target: { value: "new@corp.test" } });
		fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
		await waitFor(() => expect(adminUsersAPI.update).toHaveBeenCalled());
		expect(await screen.findByRole("alert")).toHaveTextContent(message);
		expect(screen.getByLabelText(/^Email/)).toHaveValue("a@x.test");
	});
});
