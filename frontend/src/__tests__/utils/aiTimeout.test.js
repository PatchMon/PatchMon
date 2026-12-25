import { afterEach, describe, expect, it, vi } from "vitest";
import api, { aiAPI } from "../../utils/api";

describe("AI calls", () => {
	afterEach(() => vi.restoreAllMocks());

	it.each([
		["assist", () => aiAPI.assist({ question: "why?" })],
		["testConnection", () => aiAPI.testConnection()],
	])("%s waits longer than the server's 55 seconds", (_name, call) => {
		const post = vi.spyOn(api, "post").mockResolvedValue({ data: {} });
		call();
		expect(post.mock.calls[0][2].timeout).toBeGreaterThan(55 * 1000);
	});

	it("testConnection sends no body, so the server sees the user leave", () => {
		const post = vi.spyOn(api, "post").mockResolvedValue({ data: {} });
		aiAPI.testConnection();
		expect(post.mock.calls[0][1]).toBeUndefined();
	});
});
