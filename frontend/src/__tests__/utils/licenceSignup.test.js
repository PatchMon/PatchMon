import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	licenceManageURL,
	SIGNUP_STATE_KEY,
	signupURL,
	startSignup,
	takeSignupFromWizard,
	WIZARD_SIGNUP_KEY,
} from "../../utils/licenceSignup";

describe("startSignup", () => {
	const original = window.location;
	beforeEach(() => {
		sessionStorage.clear();
		Object.defineProperty(window, "location", {
			configurable: true,
			value: {
				...original,
				origin: "https://pm.example.invalid",
				assign: vi.fn(),
			},
		});
	});
	afterEach(() => {
		Object.defineProperty(window, "location", {
			configurable: true,
			value: original,
		});
	});

	it("marks a signup from the wizard", () => {
		startSignup(
			"https://portal.example.invalid",
			"inst-1",
			{},
			{ fromWizard: true },
		);
		expect(sessionStorage.getItem(WIZARD_SIGNUP_KEY)).toBe("1");
		expect(sessionStorage.getItem(SIGNUP_STATE_KEY)).toMatch(
			/^[A-Za-z0-9_-]{43}$/,
		);
	});

	it("drops a stale wizard mark when a later signup starts elsewhere", () => {
		startSignup(
			"https://portal.example.invalid",
			"inst-1",
			{},
			{ fromWizard: true },
		);
		startSignup("https://portal.example.invalid", "inst-1", {});
		expect(sessionStorage.getItem(WIZARD_SIGNUP_KEY)).toBeNull();
		expect(takeSignupFromWizard()).toBe(false);
	});
});

describe("licenceManageURL", () => {
	it("uses the licence id, then the install id, then the pricing page", () => {
		const base = "https://portal.example.invalid";
		expect(
			licenceManageURL(base, { licenceId: "lic_1 2", installId: "inst-1" }),
		).toBe(`${base}/patchmon/self-hosted/setup?licence=lic_1%202`);
		expect(licenceManageURL(base, { licenceId: "", installId: "a b&c" })).toBe(
			`${base}/patchmon/self-hosted/setup?install=a%20b%26c`,
		);
		expect(licenceManageURL(base, {})).toBe(`${base}/patchmon/pricing`);
	});
});

describe("signupURL", () => {
	const args = ["https://portal.example.invalid", "i", "r", "s", undefined];

	it("names an offline server only when told to", () => {
		expect(signupURL(...args)).not.toContain("delivery");
		expect(
			new URL(signupURL(...args, { offline: true })).searchParams.get(
				"delivery",
			),
		).toBe("offline");
	});
});
