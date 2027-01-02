import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const refresh = vi.hoisted(() => vi.fn());
vi.mock("../../utils/sessionRefresh", () => ({ requestTokenRefresh: refresh }));

import golden from "../../../../server-source-code/internal/auth/portalhandoff/testdata/golden_assertion.json";
import {
	formatBillingDate,
	formatMinorUnits,
	takeAccountLinkMarker,
} from "../../utils/accountLink";
import api, { accountLinkAPI } from "../../utils/api";
import { memoryStorage } from "../memoryStorage";

it("finds the marker of the hand-off's golden assertion, once", () => {
	vi.stubGlobal("localStorage", memoryStorage());
	const mark = (state) =>
		localStorage.setItem(
			`patchmon.account_link.${state}`,
			JSON.stringify({ userId: "u1", returnPath: "/hosts", at: Date.now() }),
		);
	mark("other");
	expect(takeAccountLinkMarker(golden.token)).toBeNull();
	mark(golden.nonce);
	expect(takeAccountLinkMarker(golden.token)).toEqual({
		userId: "u1",
		returnPath: "/settings/billing",
		expired: false,
	});
	expect(takeAccountLinkMarker(golden.token)).toBeNull();
	expect(localStorage.length).toBe(1);
	vi.unstubAllGlobals();
});

const money = (value, currency) =>
	new Intl.NumberFormat(undefined, { style: "currency", currency }).format(
		value,
	);

describe("formatMinorUnits", () => {
	it.each([
		[12000, "GBP", money(120, "GBP")],
		[-500, "GBP", money(-5, "GBP")],
		[0, "GBP", money(0, "GBP")],
		[null, "GBP", null],
		[100, "", null],
		[100, "not a currency", null],
	])("%s %s", (amount, currency, expected) => {
		expect(formatMinorUnits(amount, currency)).toBe(expected);
	});

	it("does not divide a currency without minor units", () => {
		expect(formatMinorUnits(1200, "JPY")).toBe(money(1200, "JPY"));
	});
});

describe("calendar dates", () => {
	const zone = process.env.TZ;
	afterEach(() => {
		if (zone === undefined) delete process.env.TZ;
		else process.env.TZ = zone;
	});

	it.each([
		["America/New_York", 300],
		["UTC", 0],
		["Pacific/Auckland", -780],
	])("keeps calendar dates on their day in %s", (name, offset) => {
		process.env.TZ = name;
		expect(new Date(2027, 0, 1).getTimezoneOffset()).toBe(offset);
		const firstOfMarch = new Intl.DateTimeFormat(undefined, {
			day: "numeric",
			month: "short",
			year: "numeric",
			timeZone: "UTC",
		}).format(Date.UTC(2027, 2, 1));
		expect(formatBillingDate("2027-03-01")).toBe(firstOfMarch);
	});
});

it("rejects what is not a calendar date", () => {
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
