import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	SIGNUP_STATE_KEY,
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
