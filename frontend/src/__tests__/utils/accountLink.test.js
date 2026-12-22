import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const refresh = vi.hoisted(() => vi.fn());
vi.mock("../../utils/sessionRefresh", () => ({ requestTokenRefresh: refresh }));

import golden from "../../../../server-source-code/internal/auth/portalhandoff/testdata/golden_assertion.json";
import {
	answersAccountLink,
	formatBillingDate,
	formatMinorUnits,
} from "../../utils/accountLink";
import api, { accountLinkAPI } from "../../utils/api";

it("reads the nonce of the hand-off's golden assertion", () => {
	expect(answersAccountLink(golden.token, { state: golden.nonce })).toBe(true);
	expect(answersAccountLink(golden.token, { state: "other" })).toBe(false);
	expect(answersAccountLink(golden.token, null)).toBe(false);
});

describe("formatMinorUnits", () => {
	it.each([
		[12000, "GBP", "£120.00"],
		[-500, "GBP", "-£5.00"],
		[0, "GBP", "£0.00"],
		[null, "GBP", null],
		[100, "", null],
		[100, "not a currency", null],
	])("%s %s", (amount, currency, expected) => {
		expect(formatMinorUnits(amount, currency)).toBe(expected);
	});

	it("does not divide a currency without minor units", () => {
		expect(formatMinorUnits(1200, "JPY")).toMatch(/1,200$/);
	});
});

it("keeps calendar dates on their day", () => {
	expect(formatBillingDate("2027-03-01")).toMatch(/\b1\b/);
	expect(formatBillingDate("2027-03-01")).toMatch(/Mar/);
	for (const bad of [null, undefined, "", "soon", "2027-13-45"]) {
		expect(formatBillingDate(bad)).toBeNull();
	}
});

describe("requests", () => {
	const original = api.defaults.adapter;
	let sent;
	const answer = (status, data) => {
		api.defaults.adapter = (config) => {
			sent.push(config);
			return Promise.reject(
				Object.assign(new Error(String(status)), {
					config,
					response: { status, data, headers: {} },
				}),
			);
		};
	};
	beforeEach(() => {
		sent = [];
		refresh.mockReset();
	});
	afterEach(() => {
		api.defaults.adapter = original;
	});

	it("does not replay cloud/complete once the server says the session ended", async () => {
		const expired = vi.fn();
		window.addEventListener("auth:session-expired", expired);
		answer(401, { code: "session_ended" });
		await expect(accountLinkAPI.cloudComplete("a.b.c")).rejects.toThrow();
		window.removeEventListener("auth:session-expired", expired);
		expect(sent).toHaveLength(1);
		expect(refresh).not.toHaveBeenCalled();
		expect(expired).toHaveBeenCalledTimes(1);
	});

	it("still refreshes an aged access token and repeats", async () => {
		refresh.mockResolvedValue({});
		answer(401, { error: "Unauthorized" });
		await expect(accountLinkAPI.cloudComplete("a.b.c")).rejects.toThrow();
		expect(refresh).toHaveBeenCalledTimes(1);
		expect(sent).toHaveLength(2);
	});

	it("sends the agreed bodies", async () => {
		answer(503, {});
		await accountLinkAPI.cloudStart("/settings/billing").catch(() => {});
		await accountLinkAPI.cloudComplete("a.b.c").catch(() => {});
		expect(sent.map((c) => [c.url, JSON.parse(c.data)])).toEqual([
			[
				"/account-link/cloud/start",
				{ return_path: "/settings/billing", confirm_email: null },
			],
			["/account-link/cloud/complete", { assertion: "a.b.c" }],
		]);
	});
});
