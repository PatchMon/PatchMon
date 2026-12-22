import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, expect, it, vi } from "vitest";
import UsersTab from "../../components/settings/UsersTab";
import { adminUsersAPI } from "../../utils/api";

const mocks = vi.hoisted(() => ({
	confirm: vi.fn(),
	toast: { success: vi.fn(), error: vi.fn() },
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ user: { id: "me", role: "superadmin" } }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => mocks.confirm,
}));
vi.mock("../../contexts/SettingsContext", () => ({
	useSettings: () => ({ settings: {} }),
}));
vi.mock("../../contexts/ToastContext", () => ({ useToast: () => mocks.toast }));
vi.mock("../../utils/calendarApi", async (original) => ({
	...(await original()),
	calendarAPI: { userFeedCount: () => Promise.resolve({ feeds: 0 }) },
}));
vi.mock("../../utils/api", () => ({
	adminUsersAPI: { list: vi.fn(), confirmEmail: vi.fn() },
	permissionsAPI: {
		getRoles: vi.fn(() =>
			Promise.resolve({ data: [{ role: "superadmin" }, { role: "user" }] }),
		),
	},
	settingsAPI: { get: vi.fn(() => Promise.resolve({ data: {} })) },
	formatDate: String,
	formatDateOnly: () => "2026-01-01",
}));

const BUTTON = { name: "Confirm this email" };
const openEditor = async (over) => {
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
					...over,
				},
			],
		},
	});
	render(
		<QueryClientProvider client={new QueryClient()}>
			<MemoryRouter>
				<UsersTab />
			</MemoryRouter>
		</QueryClientProvider>,
	);
	const [edit] = await screen.findAllByRole("button", { name: "Edit alice" });
	fireEvent.click(edit);
	await screen.findByRole("button", { name: "Save changes" });
};

beforeEach(() => vi.clearAllMocks());

it("is not there unless the server offers it", async () => {
	await openEditor();
	expect(screen.queryByRole("button", BUTTON)).toBeNull();
});

it("says what it does, asks, and sends the address that was shown", async () => {
	mocks.confirm.mockResolvedValue(true);
	adminUsersAPI.confirmEmail.mockResolvedValue({ data: {} });
	await openEditor({ email_confirmable: true });
	expect(
		screen.getByText(/This only lets them join for support tickets/),
	).toBeInTheDocument();
	fireEvent.change(screen.getByDisplayValue("a@x.test"), {
		target: { value: "typed@x.test" },
	});
	fireEvent.click(screen.getByRole("button", BUTTON));
	await waitFor(() =>
		expect(adminUsersAPI.confirmEmail).toHaveBeenCalledWith(
			"alice",
			"a@x.test",
		),
	);
	expect(mocks.confirm.mock.calls[0][0].message).toMatch(
		/Does a@x\.test belong to "alice"\? This only lets them join for support tickets/,
	);
	await waitFor(() => expect(screen.queryByRole("button", BUTTON)).toBeNull());
	expect(screen.getByDisplayValue("typed@x.test")).toBeInTheDocument();
	expect(mocks.toast.success).toHaveBeenCalledWith(
		'Email confirmed for "alice"',
	);
});

it("does nothing when the question is cancelled", async () => {
	mocks.confirm.mockResolvedValue(false);
	await openEditor({ email_confirmable: true });
	fireEvent.click(screen.getByRole("button", BUTTON));
	await waitFor(() => expect(mocks.confirm).toHaveBeenCalled());
	expect(adminUsersAPI.confirmEmail).not.toHaveBeenCalled();
});

it("closes and reads the users again when somebody changed the user", async () => {
	mocks.confirm.mockResolvedValue(true);
	adminUsersAPI.confirmEmail.mockRejectedValue({ response: { status: 409 } });
	await openEditor({ email_confirmable: true });
	const reads = adminUsersAPI.list.mock.calls.length;
	fireEvent.click(screen.getByRole("button", BUTTON));
	await waitFor(() =>
		expect(mocks.toast.error).toHaveBeenCalledWith(
			expect.stringContaining("nothing was confirmed"),
		),
	);
	expect(screen.queryByRole("button", { name: "Save changes" })).toBeNull();
	await waitFor(() =>
		expect(adminUsersAPI.list.mock.calls.length).toBeGreaterThan(reads),
	);
});

it("can be pressed again after the session was renewed", async () => {
	mocks.confirm.mockResolvedValue(true);
	adminUsersAPI.confirmEmail
		.mockRejectedValueOnce({
			response: { status: 401, data: { error: "Unauthorized" } },
		})
		.mockResolvedValue({ data: {} });
	await openEditor({ email_confirmable: true });
	const reads = adminUsersAPI.list.mock.calls.length;
	fireEvent.click(screen.getByRole("button", BUTTON));
	await waitFor(() =>
		expect(mocks.toast.error).toHaveBeenCalledWith(
			"PatchMon could not confirm your session. Try again.",
		),
	);
	await waitFor(() =>
		expect(adminUsersAPI.list.mock.calls.length).toBeGreaterThan(reads),
	);
	fireEvent.click(screen.getByRole("button", BUTTON));
	await waitFor(() =>
		expect(mocks.toast.success).toHaveBeenCalledWith(
			'Email confirmed for "alice"',
		),
	);
});
