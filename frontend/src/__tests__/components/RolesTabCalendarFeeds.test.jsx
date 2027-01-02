import { beforeEach, describe, expect, it, vi } from "vitest";
import { confirmRoleFeedLoss } from "../../components/settings/RolesTab";

const feeds = vi.hoisted(() => ({ roleFeedCount: vi.fn() }));
const api = vi.hoisted(() => ({ getRoles: vi.fn(), updateRole: vi.fn() }));

vi.mock("../../utils/api", () => ({
	default: {},
	permissionsAPI: {
		getRoles: () => api.getRoles(),
		updateRole: (role, p) => api.updateRole(role, p),
	},
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ refreshPermissions: vi.fn() }),
}));
vi.mock("../../contexts/ConfirmContext", () => ({
	useConfirm: () => vi.fn(() => Promise.resolve(true)),
}));
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));

vi.mock("../../utils/calendarApi", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		calendarAPI: { roleFeedCount: (role) => feeds.roleFeedCount(role) },
	};
});

const keep = { can_view_calendar: true, can_subscribe_calendar: true };

describe("saving a role that loses a calendar permission", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		feeds.roleFeedCount.mockResolvedValue({ feeds: 5, users: 2 });
	});

	it("asks first, naming the feeds and users it deletes", async () => {
		const confirm = vi.fn(() => Promise.resolve(false));
		const ok = await confirmRoleFeedLoss(confirm, "readonly", {
			...keep,
			can_subscribe_calendar: false,
		});
		expect(ok).toBe(false);
		expect(feeds.roleFeedCount).toHaveBeenCalledWith("readonly");
		expect(confirm.mock.calls[0][0].message).toMatch(
			/^This deletes 5 calendar feeds belonging to 2 users\./,
		);
	});

	it("goes ahead once confirmed", async () => {
		const confirm = vi.fn(() => Promise.resolve(true));
		expect(
			await confirmRoleFeedLoss(confirm, "readonly", {
				...keep,
				can_view_calendar: false,
			}),
		).toBe(true);
	});

	it("does not ask when the role keeps both permissions", async () => {
		const confirm = vi.fn();
		expect(await confirmRoleFeedLoss(confirm, "readonly", keep)).toBe(true);
		expect(feeds.roleFeedCount).not.toHaveBeenCalled();
		expect(confirm).not.toHaveBeenCalled();
	});

	it("does not ask when no user of the role has a feed", async () => {
		feeds.roleFeedCount.mockResolvedValue({ feeds: 0, users: 0 });
		const confirm = vi.fn();
		expect(await confirmRoleFeedLoss(confirm, "readonly", {})).toBe(true);
		expect(confirm).not.toHaveBeenCalled();
	});

	it("still asks when the feed count fails", async () => {
		feeds.roleFeedCount.mockRejectedValue(new Error("500"));
		const confirm = vi.fn(() => Promise.resolve(false));
		expect(await confirmRoleFeedLoss(confirm, "readonly", {})).toBe(false);
		expect(confirm.mock.calls[0][0].message).toMatch(
			/^Could not check whether users of the "readonly" role have calendar feeds\./,
		);
	});
});

describe("the role card Save button", () => {
	it("saves once however often it is clicked while the feed count is pending", async () => {
		const { render, screen, fireEvent, waitFor } = await import(
			"@testing-library/react"
		);
		const { QueryClient, QueryClientProvider } = await import(
			"@tanstack/react-query"
		);
		const { default: RolesTab } = await import(
			"../../components/settings/RolesTab"
		);
		vi.clearAllMocks();
		const pending = [];
		feeds.roleFeedCount.mockImplementation(
			() => new Promise((resolve) => pending.push(resolve)),
		);
		api.getRoles.mockResolvedValue({
			data: [{ role: "ops", can_view_hosts: true }],
		});
		api.updateRole.mockResolvedValue({ data: {} });
		vi.stubGlobal(
			"fetch",
			vi.fn(() => Promise.resolve({ ok: false })),
		);
		render(
			<QueryClientProvider
				client={
					new QueryClient({ defaultOptions: { queries: { retry: false } } })
				}
			>
				<RolesTab />
			</QueryClientProvider>,
		);
		const [edit] = await screen.findAllByTitle("Edit role permissions");
		fireEvent.click(edit);
		const save = await screen.findByRole("button", { name: "Save" });
		fireEvent.click(save);
		fireEvent.click(save);
		await waitFor(() => expect(save).toBeDisabled());
		fireEvent.click(save);
		expect(feeds.roleFeedCount).toHaveBeenCalledTimes(1);
		for (const resolve of pending) resolve({ feeds: 0, users: 0 });
		await waitFor(() => expect(api.updateRole).toHaveBeenCalledTimes(1));
		vi.unstubAllGlobals();
	});
});
