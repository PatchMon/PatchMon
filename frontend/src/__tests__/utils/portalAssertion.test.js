import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	capturePortalAssertion,
	expectPortalReauth,
	isPortalSignInPath,
	isSameOriginPath,
	markPortalReauth,
	takePortalAssertion,
	takePortalReauth,
} from "../../utils/portalAssertion";
import { memoryStorage } from "../memoryStorage";

describe("portal assertion capture", () => {
	afterEach(() => {
		takePortalAssertion();
		window.history.replaceState(null, "", "/");
	});

	it("takes the assertion out of the address bar and hands it over once", () => {
		window.history.replaceState(
			{ keep: 1 },
			"",
			"/login/portal#assertion=a.b.c",
		);
		capturePortalAssertion();
		expect(window.location.pathname).toBe("/login/portal");
		expect(window.location.hash).toBe("");
		expect(window.history.state).toEqual({ keep: 1 });
		expect(takePortalAssertion()).toBe("a.b.c");
		expect(takePortalAssertion()).toBeNull();
	});

	it("reads the fragment itself when nothing captured it earlier", () => {
		window.history.replaceState(null, "", "/login/portal#assertion=x.y.z");
		expect(takePortalAssertion()).toBe("x.y.z");
		expect(window.location.hash).toBe("");
	});

	it("accepts a trailing slash on the page path", () => {
		window.history.replaceState(null, "", "/login/portal/#assertion=t.s.x");
		expect(takePortalAssertion()).toBe("t.s.x");
		expect(window.location.hash).toBe("");
	});

	it("leaves other pages alone", () => {
		window.history.replaceState(null, "", "/hosts#assertion=a.b.c");
		capturePortalAssertion();
		expect(window.location.hash).toBe("#assertion=a.b.c");
		window.history.replaceState(null, "", "/");
		expect(takePortalAssertion()).toBeNull();
	});

	it("clears a fragment without an assertion", () => {
		window.history.replaceState(null, "", "/login/portal#other=1");
		expect(takePortalAssertion()).toBeNull();
		expect(window.location.hash).toBe("");
	});
});

describe("isPortalSignInPath", () => {
	it.each([
		["/login/portal", true],
		["/login/portal/", true],
		["/login/portals", false],
		["/login", false],
	])("%s -> %s", (value, expected) => {
		expect(isPortalSignInPath(value)).toBe(expected);
	});
});

describe("isSameOriginPath", () => {
	it.each([
		["/", true],
		["/login/connect-sso", true],
		["/?oidc=success", true],
		["/?portal=success", true],
		["/oauth/authorize?client_id=x", true],
		["//evil.example", false],
		["/\\evil.example", false],
		["/\t/evil.example/", false],
		["/\n/evil.example/", false],
		["/\r/evil.example/", false],
		["/\u007f", false],
		["https://evil.example", false],
		["", false],
		[undefined, false],
	])("%s -> %s", (value, expected) => {
		expect(isSameOriginPath(value)).toBe(expected);
	});
});

describe("return to My Profile after a fresh sign-in", () => {
	const KEY = "patchmon.portal_reauth";

	beforeEach(() => {
		vi.stubGlobal("localStorage", memoryStorage());
	});

	afterEach(() => {
		sessionStorage.clear();
		vi.unstubAllGlobals();
		vi.useRealTimers();
	});

	it("is taken once", () => {
		markPortalReauth("u1");
		expect(takePortalReauth("u1")).toBe(true);
		expectPortalReauth();
		expect(takePortalReauth("u1")).toBe(false);
	});

	it("is taken in the new tab an emailed link opens, and then no longer in the first one", () => {
		markPortalReauth("u1");
		sessionStorage.clear();
		expectPortalReauth();
		expect(takePortalReauth("u1")).toBe(true);
		expectPortalReauth();
		expect(takePortalReauth("u1")).toBe(false);
	});

	it("is left alone by a tab that no sign-in reaches", () => {
		markPortalReauth("u1");
		sessionStorage.clear();
		expect(takePortalReauth("u1")).toBe(false);
		expectPortalReauth();
		expect(takePortalReauth("u1")).toBe(true);
	});

	it("is dropped when somebody else signs in", () => {
		markPortalReauth("u1");
		expect(takePortalReauth("u2")).toBe(false);
		expect(localStorage.getItem(KEY)).toBeNull();
	});

	it("lasts twenty minutes", () => {
		vi.useFakeTimers();
		markPortalReauth("u1");
		vi.advanceTimersByTime(19 * 60 * 1000);
		expect(takePortalReauth("u1")).toBe(true);
		markPortalReauth("u1");
		vi.advanceTimersByTime(20 * 60 * 1000);
		expect(takePortalReauth("u1")).toBe(false);
		expect(localStorage.getItem(KEY)).toBeNull();
	});

	it.each([
		"not json",
		"null",
		"1",
		'{"userId":"u1"}',
		`{"userId":"u1","at":${Date.now() + 24 * 60 * 60 * 1000}}`,
	])("ignores %s", (value) => {
		localStorage.setItem(KEY, value);
		expectPortalReauth();
		expect(takePortalReauth("u1")).toBe(false);
		expect(localStorage.getItem(KEY)).toBeNull();
	});
});
