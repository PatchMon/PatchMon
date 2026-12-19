import { describe, expect, it } from "vitest";
import { overLimitNoticeText } from "../../utils/licenceDisplay";

const REFUSED =
	"You are over a licence limit. New hosts are refused until you remove hosts or raise the limit. Hosts above the limit are read-only.";

describe("overLimitNoticeText", () => {
	it("uses the refused wording on a managed licence", () => {
		expect(overLimitNoticeText({ managed: true, seats: {} }, [])).toBe(REFUSED);
	});

	it("uses the refused wording when the context is over its host cap without a managed licence", () => {
		expect(
			overLimitNoticeText({ managed: false, seats: { over: true } }, []),
		).toBe(REFUSED);
	});

	it("names one module limit", () => {
		expect(
			overLimitNoticeText({ seats: {} }, [
				{ label: "macOS agents", over: true, enforced: true },
			]),
		).toBe(
			"You are over a licence limit: macOS agents. Remove hosts that use it, or raise the limit.",
		);
	});

	it("names several module limits and leaves out ones not enforced", () => {
		expect(
			overLimitNoticeText({ seats: {} }, [
				{ label: "macOS agents", over: true, enforced: true },
				{ label: "CVE scanning hosts", over: true, enforced: false },
				{ label: "Other agents", over: true, enforced: true },
				{ label: "Quiet", over: false, enforced: true },
			]),
		).toBe(
			"You are over a licence limit: macOS agents, Other agents. Remove hosts that use them, or raise the limit.",
		);
	});

	it("falls back to a generic line when no enforced limit is named", () => {
		expect(
			overLimitNoticeText({ seats: {} }, [
				{ label: "CVE scanning hosts", over: true, enforced: false },
			]),
		).toBe("You are over a licence limit. Remove hosts or raise the limit.");
	});
});
