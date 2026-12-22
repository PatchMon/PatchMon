import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	isInvoiceId,
	openInPortal,
	opensSignedIn,
	PORTAL_OPEN_LIMIT_MS,
	stopOpening,
} from "../../utils/portalOpen";
import known from "../fixtures/browser-proof/status-known.json";
import otherAddress from "../fixtures/browser-proof/status-other-address.json";
import unknown from "../fixtures/browser-proof/status-unknown.json";
import answer from "../fixtures/portal-links/portal-link.json";
import status from "../fixtures/portal-links/status.json";
import { blankTab } from "../portalTab";

const PORTAL = "https://portal.example.com";
const PLAIN = `${PORTAL}/patchmon/go/invoices?workspace=a.example.test`;

describe("opensSignedIn", () => {
	it("needs a live link, the known browser and the right to portal links", () => {
		expect(opensSignedIn(status)).toBe(true);
		for (const other of [known, unknown, otherAddress, null, undefined]) {
			expect(opensSignedIn(other)).toBe(false);
		}
		const { scopes } = status.me;
		expect(opensSignedIn({ ...status, available: false })).toBe(false);
		for (const me of [
			{ ...unknown.me, scopes },
			{ ...otherAddress.me, scopes },
			{ ...status.me, status: "reconnect" },
			{ ...status.me, scopes: undefined },
		]) {
			expect(opensSignedIn({ ...status, me })).toBe(false);
		}
	});
});

describe("isInvoiceId", () => {
	it("takes whole numbers only", () => {
		expect(isInvoiceId("1042")).toBe(true);
		for (const id of ["", "0", "01", "1/2", "x", undefined, "1".repeat(19)]) {
			expect(isInvoiceId(id)).toBe(false);
		}
	});
});

describe("openInPortal", () => {
	let tab;
	beforeEach(() => {
		vi.useFakeTimers();
		tab = blankTab();
		vi.spyOn(window, "open").mockReturnValue(tab);
	});
	afterEach(() => {
		vi.useRealTimers();
		vi.restoreAllMocks();
	});
	const open = (request, over) =>
		openInPortal({ href: PLAIN, portalUrl: PORTAL, request, ...over });

	it("opens the tab before asking, and cuts its way back here", async () => {
		const request = vi.fn(() => {
			expect(window.open).toHaveBeenCalledWith("", "_blank");
			expect(tab.opener).toBeNull();
			return Promise.resolve(answer.url);
		});
		const done = open(request);
		const { head, title, body } = tab.document;
		expect(title).toBe("Opening the PatchMon portal");
		expect(head.querySelector('meta[name="referrer"]').content).toBe(
			"no-referrer",
		);
		expect(head.querySelector("meta[http-equiv]").getAttribute("content")).toBe(
			`15;url=${PLAIN}`,
		);
		expect(head.querySelector('meta[name="viewport"]').content).toContain(
			"width=device-width",
		);
		expect(body.querySelector("a").href).toBe(PLAIN);
		await done;
		expect(tab.went).toEqual([
			{ href: answer.url, rel: "noopener noreferrer" },
		]);
		expect(tab.document.documentElement.outerHTML).not.toContain("pmlo1_");
		expect(document.documentElement.outerHTML).not.toContain("pmlo1_");
	});

	it.each([
		["refuses the tab", null],
		["gives a tab that is already closed", { closed: true }],
	])("leaves the click alone when the browser %s", (_, refused) => {
		window.open.mockReturnValue(refused);
		const request = vi.fn();
		expect(open(request)).toBeNull();
		expect(request).not.toHaveBeenCalled();
	});

	it("goes to the plain page when the sign-in changes meanwhile", async () => {
		let arrive;
		let signal;
		const onFailed = vi.fn();
		const done = open(
			(s) => {
				signal = s;
				return new Promise((resolve) => {
					arrive = resolve;
				});
			},
			{ onFailed },
		);
		stopOpening();
		expect(signal.aborted).toBe(true);
		arrive(answer.url);
		await done;
		expect(tab.went.map((w) => w.href)).toEqual([PLAIN]);
		tab.went.length = 0;
		await open(() => Promise.resolve(answer.url));
		expect(tab.went.map((w) => w.href)).toEqual([answer.url]);
	});

	it("goes to the plain page when the sign-in changes just after the answer", async () => {
		let arrive;
		const done = open(
			() =>
				new Promise((resolve) => {
					arrive = resolve;
				}),
		);
		arrive(answer.url);
		stopOpening();
		await done;
		expect(tab.went.map((w) => w.href)).toEqual([PLAIN]);
	});

	it("goes to the plain page after a failure", async () => {
		const onFailed = vi.fn();
		const error = new Error("no");
		await open(() => Promise.reject(error), { onFailed });
		expect(tab.went.map((w) => w.href)).toEqual([PLAIN]);
		expect(onFailed).toHaveBeenCalledWith(error);
	});

	it("goes to the plain page when the answer is slow, and ignores it later", async () => {
		let arrive;
		let signal;
		const done = open((s) => {
			signal = s;
			return new Promise((resolve) => {
				arrive = resolve;
			});
		});
		await vi.advanceTimersByTimeAsync(PORTAL_OPEN_LIMIT_MS - 1);
		expect(tab.went).toEqual([]);
		await vi.advanceTimersByTimeAsync(1);
		await done;
		expect(signal.aborted).toBe(true);
		arrive(answer.url);
		await vi.advanceTimersByTimeAsync(0);
		expect(tab.went.map((w) => w.href)).toEqual([PLAIN]);
	});

	it.each([
		["https://evil.example/patchmon/link/open#pmlo1_x", PORTAL],
		[`${PORTAL}.evil.example/patchmon/link/open#pmlo1_x`, PORTAL],
		[`${PORTAL}@evil.example/patchmon/link/open#pmlo1_x`, PORTAL],
		[`${PORTAL}/patchmon/link/open?x#pmlo1_x`, PORTAL],
		[`${PORTAL}/elsewhere#pmlo1_x`, PORTAL],
		["javascript:alert(1)", PORTAL],
		[undefined, PORTAL],
		["undefined/patchmon/link/open#pmlo1_x", undefined],
		[
			"http://portal.example.com/patchmon/link/open#pmlo1_x",
			"http://portal.example.com",
		],
	])("never sends the tab to %s", async (address, portalUrl) => {
		await open(() => Promise.resolve(address), { portalUrl });
		expect(tab.went.map((w) => w.href)).toEqual([PLAIN]);
	});

	it("does nothing to a tab that has already left", async () => {
		const done = open(() => Promise.resolve(answer.url));
		Object.defineProperty(tab, "document", {
			get: () => {
				throw new DOMException("cross-origin", "SecurityError");
			},
		});
		await done;
		expect(tab.went).toEqual([]);
		expect(tab.location.replace).not.toHaveBeenCalled();
	});

	it("still leads somewhere when the empty tab cannot be written to", async () => {
		tab = { ...blankTab(), document: null };
		window.open.mockReturnValue(tab);
		const request = vi.fn();
		await open(request);
		expect(tab.location.replace).toHaveBeenCalledWith(PLAIN);
		expect(request).not.toHaveBeenCalled();
	});
});
