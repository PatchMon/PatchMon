import { describe, expect, it } from "vitest";
import { internalLinkTarget } from "../../components/policies/useUnsavedChangesGuard";

const loc = {
	href: "http://app.test/policies/p1?tab=schedule",
	origin: "http://app.test",
	pathname: "/policies/p1",
	search: "?tab=schedule",
};

const click = (href, extra = {}) => {
	const a = document.createElement("a");
	a.setAttribute("href", href);
	for (const [k, v] of Object.entries(extra.attrs || {})) a.setAttribute(k, v);
	document.body.appendChild(a);
	const span = document.createElement("span");
	a.appendChild(span);
	return { target: span, button: 0, defaultPrevented: false, ...extra.event };
};

describe("internalLinkTarget", () => {
	it("returns in-app destinations", () => {
		expect(internalLinkTarget(click("http://app.test/hosts?x=1"), loc)).toBe(
			"/hosts?x=1",
		);
	});

	it("ignores new-tab clicks, other origins, downloads and the same page", () => {
		expect(
			internalLinkTarget(click("/hosts", { event: { metaKey: true } }), loc),
		).toBeNull();
		expect(internalLinkTarget(click("https://other.test/x"), loc)).toBeNull();
		expect(
			internalLinkTarget(click("/x", { attrs: { target: "_blank" } }), loc),
		).toBeNull();
		expect(
			internalLinkTarget(click("/x", { attrs: { download: "" } }), loc),
		).toBeNull();
		expect(
			internalLinkTarget(
				click("http://app.test/policies/p1?tab=schedule"),
				loc,
			),
		).toBeNull();
	});
});
