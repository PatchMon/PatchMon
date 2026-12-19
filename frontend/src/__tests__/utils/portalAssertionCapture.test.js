import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

const mainSource = readFileSync(resolve(__dirname, "../../main.jsx"), "utf8");

describe("assertion capture at start-up", () => {
	afterEach(() => {
		window.history.replaceState(null, "", "/");
	});

	it("is the first import in main.jsx", () => {
		const firstImport = mainSource
			.split("\n")
			.find((line) => line.startsWith("import "));
		expect(firstImport).toBe('import "./portalAssertionCapture";');
	});

	it("strips the assertion as soon as the module is loaded", async () => {
		window.history.replaceState(null, "", "/login/portal#assertion=a.b.c");
		vi.resetModules();
		await import("../../portalAssertionCapture");
		expect(window.location.hash).toBe("");
		expect(window.location.pathname).toBe("/login/portal");
		const { takePortalAssertion } = await import("../../utils/portalAssertion");
		expect(takePortalAssertion()).toBe("a.b.c");
	});
});
