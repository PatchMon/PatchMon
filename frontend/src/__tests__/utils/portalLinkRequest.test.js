import { afterEach, expect, it, vi } from "vitest";
import api, { accountLinkAPI } from "../../utils/api";
import { requestTokenRefresh } from "../../utils/sessionRefresh";

vi.mock("../../utils/sessionRefresh", () => ({ requestTokenRefresh: vi.fn() }));

const adapter = api.defaults.adapter;
afterEach(() => {
	api.defaults.adapter = adapter;
});

it("names the user who clicked, and is never sent again with another session", async () => {
	const sent = [];
	api.defaults.adapter = async (config) => {
		sent.push(config);
		throw Object.assign(new Error("401"), {
			config,
			response: { status: 401, data: {}, headers: {}, config },
		});
	};
	const { signal } = new AbortController();
	await expect(
		accountLinkAPI.portalLink("invoice", "1042", {
			expectedUser: "u1",
			signal,
		}),
	).rejects.toThrow("401");
	expect(sent).toHaveLength(1);
	expect(sent[0].headers.get("X-Expected-User")).toBe("u1");
	expect(JSON.parse(sent[0].data)).toEqual({ screen: "invoice", ref: "1042" });
	expect(sent[0].signal).toBe(signal);
	expect(requestTokenRefresh).not.toHaveBeenCalled();
});
