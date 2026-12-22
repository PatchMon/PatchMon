import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { formatLicenceDate, noticeText } from "../../utils/licenceDisplay";

const NOTICE = { code: "term_ending", message: "The licence term ends soon." };
const END = "2027-01-03T12:00:00Z";
const day = (iso) => formatLicenceDate(iso);
const status = (extra = {}, licence = {}) => ({
	state: "active",
	trial: true,
	modules: [
		{ key: "pmvas", state: "active" },
		{ key: "macos", state: "active" },
	],
	licence: { term_end: END, expires: END, grace_ends: END, ...licence },
	...extra,
});

describe("noticeText", () => {
	beforeEach(() => {
		vi.useFakeTimers();
		vi.setSystemTime(new Date("2026-12-22T12:00:00Z"));
	});
	afterEach(() => vi.useRealTimers());

	it("says what stops when a trial ends, and what to do", () => {
		expect(noticeText(status(), NOTICE)).toBe(
			`Your PRO trial ends on ${day(END)}, and CVE scanning, patching Macs and adding Macs will stop then. Nothing is deleted. Buy PRO to carry on, or register this server for free in the portal after the trial to cover 25 hosts.`,
		);
	});

	it("gives the later date when the licence has a grace period", () => {
		const text = noticeText(
			status({}, { grace_ends: "2027-02-02T12:00:00Z" }),
			NOTICE,
		);
		expect(text).toContain(`Your PRO trial ends on ${day(END)}.`);
		expect(text).toContain(
			`After a grace period, CVE scanning, patching Macs and adding Macs will stop on ${day("2027-02-02T12:00:00Z")}.`,
		);
	});

	it("names only the modules the trial has", () => {
		const text = noticeText(
			status({ modules: [{ key: "pmvas", state: "active" }] }),
			NOTICE,
		);
		expect(text).toContain("CVE scanning will stop then");
		expect(text).not.toContain("Macs");
	});

	it("words a paid licence for a renewal", () => {
		expect(noticeText(status({ trial: false }), NOTICE)).toBe(
			`Your licence term ends on ${day(END)}. Paying the renewal in the portal extends it.`,
		);
	});

	it("says nothing about the term of a free licence", () => {
		expect(
			noticeText(status({ trial: false }, { plan: "community" }), NOTICE),
		).toBeNull();
	});

	it("says nothing once the term has ended or the licence is not active", () => {
		expect(noticeText(status({ state: "read_only" }), NOTICE)).toBeNull();
		vi.setSystemTime(new Date("2027-01-04T12:00:00Z"));
		expect(noticeText(status({ state: "grace" }), NOTICE)).toBeNull();
	});

	it("keeps the service's own words for other notices and a missing date", () => {
		expect(noticeText(status(), { code: "other", message: "Hello" })).toBe(
			"Hello",
		);
		expect(
			noticeText(status({}, { term_end: "0001-01-01T00:00:00Z" }), NOTICE),
		).toBe(NOTICE.message);
	});
});
