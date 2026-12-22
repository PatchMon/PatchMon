import { afterEach, describe, expect, it, vi } from "vitest";

const refresh = vi.hoisted(() => vi.fn());
vi.mock("../../utils/sessionRefresh", () => ({ requestTokenRefresh: refresh }));

import api, { adminUsersAPI, supportEnrolmentAPI } from "../../utils/api";
import { clockText, codeDigits, joinFailure } from "../../utils/firstTicket";

const files = import.meta.glob("../fixtures/first-ticket/error-*.json", {
	eager: true,
	import: "default",
});
const example = (name) => files[`../fixtures/first-ticket/error-${name}.json`];
const STATUS = {
	code_invalid: 410,
	access_denied: 403,
	rate_limited: 429,
	temporarily_unavailable: 503,
	cover_unknown: 503,
	email_unusable: 422,
	session_ended: 401,
	other_address: 403,
	support_not_included: 403,
};
const refused = (data) => ({
	response: { status: STATUS[data.code] ?? 409, data },
});
const NOW = Date.parse("2026-12-22T10:00:00Z");
const failure = (name, step = "confirm") =>
	joinFailure(refused(example(name)), step, NOW);

it("has its own words for every example the server can answer", () => {
	expect(Object.keys(files)).toHaveLength(18);
	for (const [name, data] of Object.entries(files)) {
		const { text } = joinFailure(refused(data), "confirm", NOW);
		expect(text, name).toMatch(/\.$/);
		expect(text, name).not.toMatch(
			/undefined|null|_|cannot be reached at the moment\. Try again shortly/,
		);
	}
});

it.each([
	[
		"wrong-code",
		"That code is not right. Check the email and type it again.",
		false,
	],
	[
		"too-many-tries",
		"That was the last try with this code. Ask for a new one below.",
		true,
	],
	["expired", "This code has expired. Ask for a new one below.", true],
	["used", "This code can no longer be used. Ask for a new one below.", true],
])("tells a wrong code from one that is over: %s", (name, text, over) => {
	expect(failure(name)).toMatchObject({ text, codeOver: over });
	expect(failure(name).keepCode).toBeUndefined();
});

it.each(["joins-closed", "declined", "full-contact", "not-allowed"])(
	"offers no other code after %s",
	(name) => {
		expect(failure(name).denied).toBe(true);
	},
);

describe("waits", () => {
	const wait = (code, retry_after, code_expires_at = "2026-12-22T10:15:00Z") =>
		joinFailure(
			refused({ code, retry_after, code_expires_at, reason: null }),
			"confirm",
			NOW,
		);

	it("keeps the code when the wait ends first", () => {
		expect(wait("rate_limited", 120)).toEqual({
			text: "Nobody else can join for your company at the moment. Try again in 2 minutes. Your code still works.",
			until: NOW + 120000,
			keepCode: true,
		});
	});

	it("asks for a new code when the code ends first", () => {
		const at = clockText(NOW + 3600000, NOW);
		expect(failure("rate-limited")).toEqual({
			text: `Nobody else can join for your company at the moment. Try again after ${at}. You will need a new code then. You can also ask your main contact to add you.`,
			until: NOW + 3600000,
			codeOver: true,
		});
	});

	it("keeps a code that ends together with the wait", () => {
		expect(failure("try-later").keepCode).toBe(true);
	});

	it("names no end when the server gives none", () => {
		expect(failure("cover-unknown")).toEqual({
			text: "Your support plan cannot be checked at the moment. Try again shortly. Your code still works.",
			until: 0,
			keepCode: true,
		});
		expect(
			joinFailure(
				{
					response: {
						status: 429,
						data: { error: "x" },
						headers: { "retry-after": "61" },
					},
				},
				"send",
				NOW,
			),
		).toMatchObject({
			text: "No new code can be sent at the moment. Try again in 2 minutes.",
		});
	});
});

it("does not claim to know what a lost answer meant", () => {
	expect(joinFailure(new Error("Network Error"), "send").text).toBe(
		"PatchMon could not confirm that a code was sent. Look in your email before you ask for another.",
	);
	expect(joinFailure(new Error("Network Error"), "confirm")).toMatchObject({
		text: "PatchMon could not confirm your code. Try again.",
		keepCode: true,
	});
});

it("reads a pasted code", () => {
	expect(codeDigits(" 123 456\n")).toBe("123456");
	expect(codeDigits("12-34-56-78")).toBe("123456");
	expect(codeDigits("abc")).toBe("");
});

describe("requests", () => {
	const original = api.defaults.adapter;
	afterEach(() => {
		api.defaults.adapter = original;
	});

	it("never repeats the confirmation of an email as another administrator", async () => {
		const adapter = vi.fn((config) =>
			Promise.reject(
				Object.assign(new Error("401"), {
					config,
					response: { status: 401, data: {}, headers: {} },
				}),
			),
		);
		api.defaults.adapter = adapter;
		await expect(
			adminUsersAPI.confirmEmail("alice", "a@x.test"),
		).rejects.toThrow("401");
		expect(adapter).toHaveBeenCalledTimes(1);
		expect(refresh).not.toHaveBeenCalled();
	});

	it.each([
		["start", ["u1"], "/support/enrolment", undefined],
		["resend", ["u1"], "/support/enrolment/resend", undefined],
		[
			"confirm",
			["123456", "u1"],
			"/support/enrolment/confirm",
			'{"code":"123456"}',
		],
	])(
		"%s names its user and is never repeated as somebody else",
		async (name, args, url, body) => {
			const sent = [];
			api.defaults.adapter = (config) => {
				sent.push(config);
				return Promise.reject(
					Object.assign(new Error("401"), {
						config,
						response: { status: 401, data: {}, headers: {} },
					}),
				);
			};
			await expect(supportEnrolmentAPI[name](...args)).rejects.toThrow("401");
			expect(sent).toHaveLength(1);
			expect(refresh).not.toHaveBeenCalled();
			expect(sent[0].url).toBe(url);
			expect(sent[0].headers["X-Expected-User"]).toBe("u1");
			expect(sent[0].data ?? undefined).toBe(body);
		},
	);
});
