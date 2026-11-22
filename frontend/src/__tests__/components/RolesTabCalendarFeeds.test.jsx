import { beforeEach, describe, expect, it, vi } from "vitest";
import { confirmRoleFeedLoss } from "../../components/settings/RolesTab";

const feeds = vi.hoisted(() => ({ roleFeedCount: vi.fn() }));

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
});
