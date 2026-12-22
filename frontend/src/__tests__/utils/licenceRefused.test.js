import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	formatLicenceDate,
	licenceDates,
	limitValueText,
	noticeText,
	refusedRenewal,
	refusedRenewalText,
	statusBadge,
	statusSummary,
	usageText,
} from "../../utils/licenceDisplay";

const END = "2027-01-21T12:00:00Z";
const day = formatLicenceDate(END);
const refusal = (extra) => ({
	reason: "suspended",
	features_active: true,
	features_end: END,
	...extra,
});

describe("refusedRenewal", () => {
	it.each([
		["suspended", "Suspended"],
		["revoked", "Revoked"],
	])("replaces the badge for %s, trial or not", (reason, label) => {
		for (const trial of [false, true]) {
			const status = {
				state: "active",
				trial,
				refused_renewal: refusal({ reason }),
			};
			expect(refusedRenewal(status).label).toBe(label);
			expect(statusBadge(status)).toEqual({ label, className: "badge-danger" });
		}
	});

	it.each([
		undefined,
		null,
		{ reason: "constructor" },
		{ reason: "other" },
		{},
	])("ignores %o", (refused_renewal) => {
		const status = { state: "active", refused_renewal };
		expect(refusedRenewal(status)).toBeNull();
		expect(statusBadge(status).label).toBe("Active");
	});

	it.each([
		[
			{},
			`PRO features stay on until ${day}. Core features carry on after that, and nothing is deleted.`,
		],
		[
			{ features_end: null },
			"PRO features are still on. Core features carry on, and nothing is deleted.",
		],
		[
			{ features_active: false },
			`PRO features stopped on ${day}. Core features carry on, and nothing has been deleted.`,
		],
		[
			{ features_active: false, features_end: null },
			"PRO features have stopped. Core features carry on, and nothing has been deleted.",
		],
	])("says whether PRO features are on for %o", (extra, text) => {
		expect(refusedRenewalText(refusal(extra))).toBe(text);
	});

	it("drops the summary and the term notice it would repeat, but keeps why a licence is not valid", () => {
		const refused_renewal = refusal();
		const licence = { plan: "pro", term_end: "2999-01-01T00:00:00Z" };
		const notice = { code: "term_ending", message: "Soon." };
		for (const state of ["grace", "read_only"]) {
			expect(statusSummary({ state, licence, refused_renewal })).toBeNull();
			expect(statusSummary({ state, licence })).not.toBeNull();
		}
		expect(
			noticeText({ state: "active", licence, refused_renewal }, notice),
		).toBeNull();
		expect(noticeText({ state: "active", licence }, notice)).not.toBeNull();
		expect(
			statusSummary({
				state: "invalid",
				reason: "wrong_install",
				refused_renewal,
			}),
		).toMatch(/different server/);
	});
});

describe("licenceDates", () => {
	beforeEach(() => {
		vi.useFakeTimers();
		vi.setSystemTime(new Date("2026-12-22T12:00:00Z"));
	});
	afterEach(() => vi.useRealTimers());

	const PAST = "2026-12-22T00:00:00Z";
	const status = (extra = {}, licence = {}) => ({
		state: "active",
		days_left: { term: 30 },
		licence: {
			plan: "pro",
			mode: "online",
			term_end: END,
			expires: END,
			...licence,
		},
		...extra,
	});

	it("looks ahead while the term runs", () => {
		expect(licenceDates(status())).toEqual([
			`Licence term ends ${day} (30 days left)`,
			`This copy is valid until ${day} and renews daily.`,
		]);
	});

	it.each([
		["licence, in grace", { state: "grace" }],
		["licence, read-only", { state: "read_only" }],
		["trial", { state: "read_only", trial: true }],
	])("uses the past tense for an ended %s", (_name, extra) => {
		const past = formatLicenceDate(PAST);
		expect(
			licenceDates(
				status(
					{ ...extra, days_left: { term: 0 } },
					{ term_end: PAST, expires: PAST },
				),
			),
		).toEqual([
			`Licence term ended ${past}`,
			`This copy was valid until ${past}.`,
		]);
	});

	it("does not say a refused licence renews daily", () => {
		expect(licenceDates(status({ refused_renewal: refusal() }))[1]).toBe(
			`This copy is valid until ${day}.`,
		);
	});

	it("leaves out a missing term end, a Community term and a licence that is not valid", () => {
		expect(
			licenceDates(status({}, { term_end: "0001-01-01T00:00:00Z" })),
		).toHaveLength(1);
		expect(licenceDates(status({}, { plan: "community" }))).toHaveLength(1);
		expect(licenceDates(status({ state: "invalid" }))).toHaveLength(1);
		expect(licenceDates({ state: "unlicensed", licence: null })).toEqual([]);
	});
});

describe("tile numbers", () => {
	it("groups thousands", () => {
		expect(usageText(1234, 10000)).toBe("1,234 / 10,000");
		expect(usageText(1234, null)).toBe("1,234");
		expect(usageText(null, 10)).toBe("0 / 10");
		expect(limitValueText({ limit: 25000 })).toBe("25,000");
	});
});
