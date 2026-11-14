import { describe, expect, it } from "vitest";
import { safeReturnTo } from "../../utils/returnTo";

describe("safeReturnTo", () => {
	it("accepts the consent page", () => {
		expect(safeReturnTo("/oauth/authorize?x=1")).toBe("/oauth/authorize?x=1");
	});

	it("matches the server's 4096 character bound", () => {
		const prefix = "/oauth/authorize?";
		const longest = prefix + "x".repeat(4096 - prefix.length);
		expect(safeReturnTo(longest)).toBe(longest);
		expect(safeReturnTo(`${longest}x`)).toBeNull();
	});

	it.each([
		"https://evil",
		"//evil",
		"/\\evil",
		"/settings",
		"javascript:alert(1)",
		"JavaScript:alert(1)",
		"/oauth/authorize",
		"/oauth/authorize?x=1\\@evil",
		"/oauth/authorize?x=1\n//evil",
		" /oauth/authorize?x=1",
		"",
		null,
		undefined,
	])("rejects %j", (value) => {
		expect(safeReturnTo(value)).toBeNull();
	});
});
