import { afterEach, describe, expect, it } from "vitest";
import {
	capturePortalAssertion,
	isPortalSignInPath,
	isSameOriginPath,
	markPortalReauth,
	takePortalAssertion,
	takePortalReauth,
} from "../../utils/portalAssertion";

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
	afterEach(() => {
		sessionStorage.clear();
	});

	it("is taken once", () => {
		markPortalReauth();
		expect(takePortalReauth()).toBe(true);
		expect(takePortalReauth()).toBe(false);
	});

	it("expires after ten minutes", () => {
		sessionStorage.setItem(
			"portal_reauth_at",
			String(Date.now() - 10 * 60 * 1000 - 1),
		);
		expect(takePortalReauth()).toBe(false);
		expect(sessionStorage.getItem("portal_reauth_at")).toBeNull();
	});

	it("ignores a value it did not write", () => {
		sessionStorage.setItem("portal_reauth_at", "not a time");
		expect(takePortalReauth()).toBe(false);
		sessionStorage.setItem("portal_reauth_at", String(Date.now() + 60000));
		expect(takePortalReauth()).toBe(false);
	});
});
