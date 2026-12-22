import { afterEach, describe, expect, it, vi } from "vitest";
import api, { supportTicketsAPI } from "../../utils/api";
import {
	isTicketReference,
	newIdempotencyKey,
	safeFileName,
	sentLength,
	toFormData,
} from "../../utils/supportTickets";

it.each([
	["T-2652-0007", true],
	["T-123456", true],
	["T-12345", false],
	["T-1234567890123456789", false],
	["t-2652-0007", false],
	["T-2652-0007\n", false],
	["xT-2652-0007", false],
	[null, false],
])("reference %j: %s", (value, expected) => {
	expect(isTicketReference(value)).toBe(expected);
});

it("counts text as the portal receives it", () => {
	expect(sentLength("a\nb")).toBe(4);
	expect(sentLength("a\r\nb")).toBe(4);
	expect(sentLength("😀")).toBe(1);
});

it.each([
	["../../etc/passwd", ".._.._etc_passwd"],
	["a\u202Egpj.exe", "agpj.exe"],
	["a\u0000b", "ab"],
	["", "attachment"],
	[null, "attachment"],
])("cleans the file name %j", (value, expected) => {
	expect(safeFileName(value)).toBe(expected);
});

it("makes version 4 keys, also without randomUUID", () => {
	const v4 =
		/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;
	expect(newIdempotencyKey()).toMatch(v4);
	const original = crypto.randomUUID;
	Object.defineProperty(crypto, "randomUUID", {
		configurable: true,
		value: undefined,
	});
	try {
		expect(newIdempotencyKey()).toMatch(v4);
	} finally {
		Object.defineProperty(crypto, "randomUUID", {
			configurable: true,
			value: original,
		});
	}
});

describe("requests", () => {
	const original = api.defaults.adapter;
	afterEach(() => {
		api.defaults.adapter = original;
	});

	it("sends the key and the form to the ticket's own path", async () => {
		const sent = [];
		api.defaults.adapter = async (config) => {
			sent.push(config);
			return { data: {}, status: 200, headers: {}, config };
		};
		const form = toFormData({ body: "Hello", files: [] });
		await supportTicketsAPI.reply("T-2652-0007", form, {
			idempotencyKey: "k-1",
		});
		await supportTicketsAPI.download("T-2652-0007", "78");
		expect(sent[0].url).toBe("/support/tickets/T-2652-0007/replies");
		expect(sent[0].headers["Idempotency-Key"]).toBe("k-1");
		expect(sent[0].data).toBe(form);
		expect(sent[0].timeout).toBeGreaterThan(120000);
		expect(sent[1].url).toBe("/support/tickets/T-2652-0007/attachments/78");
		expect(sent[1].responseType).toBe("blob");
	});

	it.each(["7/../8", "7?x=1", "%2e%2e", "", "1234567890123456789", undefined])(
		"makes no call for the attachment id %j",
		async (id) => {
			let calls = 0;
			api.defaults.adapter = async () => {
				calls += 1;
			};
			await expect(
				supportTicketsAPI.download("T-2652-0007", id),
			).rejects.toThrow("Invalid attachment");
			expect(calls).toBe(0);
		},
	);

	it.each(["open", "all"])(
		"always names the list's state: %s",
		async (state) => {
			let sent;
			api.defaults.adapter = async (config) => {
				sent = config;
				return { data: {}, status: 200, headers: {}, config };
			};
			await supportTicketsAPI.list({ state, page: 1 });
			expect(sent.params).toEqual({ state, page: 1 });
		},
	);

	it("leaves the content type, and so the boundary, to the browser", async () => {
		const set = [];
		let body;
		class FakeXHR {
			upload = { addEventListener() {} };
			onloadend = null;
			open() {}
			setRequestHeader(name, value) {
				set.push([name.toLowerCase(), value]);
			}
			addEventListener() {}
			getAllResponseHeaders() {
				return "";
			}
			send(data) {
				body = data;
				Object.assign(this, {
					status: 201,
					readyState: 4,
					responseText: "{}",
					response: "{}",
					responseURL: "http://localhost/",
				});
				this.onloadend();
			}
		}
		vi.stubGlobal("XMLHttpRequest", FakeXHR);
		try {
			const form = toFormData({ body: "Hello", files: [] });
			await supportTicketsAPI.reply("T-2652-0007", form, {
				idempotencyKey: "k-1",
			});
			expect(body).toBe(form);
			expect(set).toContainEqual(["idempotency-key", "k-1"]);
			expect(set.map(([name]) => name)).not.toContain("content-type");
		} finally {
			vi.unstubAllGlobals();
		}
	});
});
