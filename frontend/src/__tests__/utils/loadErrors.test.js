import { describe, expect, it } from "vitest";
import { queryRetryDelay, shouldRetryQuery } from "../../utils/license";
import {
	failedToLoad,
	fetchError,
	loadErrorText,
	nullWhenMissing,
} from "../../utils/loadErrors";

const answer = (status, data, headers) => ({
	response: { status, data, headers },
});

describe("lists that could not be loaded", () => {
	it("asks a busy server twice more, after the time it names", () => {
		const busy = answer(503, {}, { "retry-after": "5" });
		expect(shouldRetryQuery(0, busy)).toBe(true);
		expect(shouldRetryQuery(1, busy)).toBe(true);
		expect(shouldRetryQuery(2, busy)).toBe(false);
		const wait = queryRetryDelay(0, busy);
		expect(wait).toBeGreaterThanOrEqual(5000);
		expect(wait).toBeLessThanOrEqual(6000);
		expect(
			queryRetryDelay(0, answer(503, {}, { "retry-after": "3600" })),
		).toBeLessThanOrEqual(16000);
		expect(queryRetryDelay(1, answer(503))).toBe(2000);
	});

	it("does not ask again for a list that is too large", () => {
		expect(shouldRetryQuery(0, answer(413))).toBe(false);
	});

	it("shows the server's text, or one that says what happened", () => {
		expect(loadErrorText(answer(413, { error: "Too large" }))).toBe(
			"Too large",
		);
		expect(loadErrorText(answer(503, "<html>"))).toMatch(/server is busy/);
		expect(loadErrorText(answer(502, "<html>"))).toMatch(/error \(502\)/);
		expect(loadErrorText({ isAxiosError: true, message: "x" })).toMatch(
			/did not answer/,
		);
	});

	it("counts only a query without data as failed", () => {
		expect(failedToLoad({ isError: true, data: undefined })).toBe(true);
		expect(failedToLoad({ isError: true, data: [] })).toBe(false);
		expect(failedToLoad({ isError: false, data: undefined })).toBe(false);
	});

	it("takes only a missing answer for nothing", () => {
		expect(nullWhenMissing(answer(404))).toBeNull();
		expect(() => nullWhenMissing(answer(413))).toThrow();
	});

	it("keeps the status and text of a fetch", async () => {
		const error = await fetchError(
			new Response('{"error":"Busy"}', {
				status: 503,
				headers: { "Retry-After": "5" },
			}),
		);
		expect(loadErrorText(error)).toBe("Busy");
		expect(shouldRetryQuery(1, error)).toBe(true);
		expect(queryRetryDelay(0, error)).toBeGreaterThanOrEqual(5000);
	});
});
