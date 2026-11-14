import { describe, expect, it } from "vitest";
import { USERNAME_AT_MESSAGE, usernameAtError } from "../../utils/username";

describe("usernameAtError", () => {
	it("refuses @ in a new username", () => {
		expect(usernameAtError("alice@corp.test")).toBe(USERNAME_AT_MESSAGE);
		expect(usernameAtError("alice")).toBe("");
	});

	it("leaves an unchanged existing username alone", () => {
		expect(usernameAtError("old@corp.test", "old@corp.test")).toBe("");
		expect(usernameAtError(" old@corp.test ", "old@corp.test")).toBe("");
	});

	it("refuses @ when an existing username is changed", () => {
		expect(usernameAtError("OLD@corp.test", "old@corp.test")).toBe(
			USERNAME_AT_MESSAGE,
		);
		expect(usernameAtError("plain@corp.test", "plain")).toBe(
			USERNAME_AT_MESSAGE,
		);
		expect(usernameAtError("renamed", "old@corp.test")).toBe("");
	});
});
