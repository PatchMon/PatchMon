import { describe, expect, it } from "vitest";
import {
	EMAIL_INVALID_MESSAGE,
	emailError,
	isValidEmail,
} from "../../utils/email";

describe("isValidEmail", () => {
	it("accepts one @ with text on both sides", () => {
		for (const v of ["a@b", "name@example.com", "x@localhost", "a+b@c.co.uk"])
			expect(isValidEmail(v)).toBe(true);
	});

	it("refuses anything else", () => {
		for (const v of [
			"",
			"plain",
			"@example.com",
			"name@",
			"a@b@c",
			"a b@example.com",
		])
			expect(isValidEmail(v)).toBe(false);
	});
});

describe("emailError", () => {
	it("checks a new address", () => {
		expect(emailError("name@example.com")).toBe("");
		expect(emailError(" name@example.com ")).toBe("");
		expect(emailError("name.example.com")).toBe(EMAIL_INVALID_MESSAGE);
	});

	it("leaves an unchanged stored address alone", () => {
		expect(emailError("legacy-no-at", "legacy-no-at")).toBe("");
		expect(emailError("LEGACY-NO-AT", "legacy-no-at")).toBe("");
	});

	it("checks a changed stored address", () => {
		expect(emailError("still-no-at", "legacy-no-at")).toBe(
			EMAIL_INVALID_MESSAGE,
		);
		expect(emailError("fixed@example.com", "legacy-no-at")).toBe("");
	});
});
