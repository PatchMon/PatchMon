import { describe, expect, it } from "vitest";
import { overLimitNotice } from "../../utils/licenceDisplay";

const SEAT =
	"You are over a licence limit. New hosts are refused until you remove hosts or raise the limit. Hosts above the limit are read-only.";
const CVE =
	"Hosts with CVE scanning or macOS are over your licence's allowance: extra hosts aren't scanned. Add a pack to cover more.";

describe("overLimitNotice", () => {
	it("uses the seat wording only when the hosts are over the seat limit", () => {
		expect(
			overLimitNotice({ managed: false, seats: { over: true } }, []),
		).toEqual({
			text: SEAT,
			licenceLink: false,
		});
	});

	it("does not use the seat wording for a managed licence over a module limit", () => {
		expect(
			overLimitNotice({ managed: true, seats: { over: false } }, [
				{ label: "macOS agents", over: true, enforced: true },
			]).text,
		).toBe(
			"You are over a licence limit: macOS agents. Remove hosts that use it, or raise the limit.",
		);
	});

	it("gives CVE scanning its own wording and a link", () => {
		expect(
			overLimitNotice({ managed: true, seats: {} }, [
				{
					label: "Hosts with CVE scanning or macOS",
					over: true,
					enforced: true,
					external: true,
				},
			]),
		).toEqual({ text: CVE, licenceLink: true });
	});

	it("names several module limits, leaves out ones not enforced, and adds the CVE line", () => {
		expect(
			overLimitNotice({ seats: {} }, [
				{ label: "macOS agents", over: true, enforced: true },
				{ label: "Old limit", over: true, enforced: false },
				{ label: "Other agents", over: true, enforced: true },
				{
					label: "Hosts with CVE scanning or macOS",
					over: true,
					enforced: true,
					external: true,
				},
				{ label: "Quiet", over: false, enforced: true },
			]).text,
		).toBe(
			`You are over a licence limit: macOS agents, Other agents. Remove hosts that use them, or raise the limit. ${CVE}`,
		);
	});

	it("falls back to a generic line when no enforced limit is named", () => {
		expect(
			overLimitNotice({ seats: {} }, [
				{ label: "Old limit", over: true, enforced: false },
			]),
		).toEqual({
			text: "You are over a licence limit. Remove hosts or raise the limit.",
			licenceLink: false,
		});
	});
});
