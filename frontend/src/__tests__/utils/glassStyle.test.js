import { describe, expect, it, vi } from "vitest";
import {
	ambientColours,
	clearShellVars,
	glassShellVars,
	hexToRgba,
	normaliseUiStyle,
	tuneAmbientColour,
} from "../../utils/glassStyle";

describe("hexToRgba", () => {
	it.each([
		["#1a1f3a", 0.6, "rgba(26, 31, 58, 0.6)"],
		["fff", 1, "rgba(255, 255, 255, 1)"],
		["#ABCDEF", 0.5, "rgba(171, 205, 239, 0.5)"],
	])("converts %s", (hex, alpha, expected) => {
		expect(hexToRgba(hex, alpha)).toBe(expected);
	});

	it.each([[undefined], [""], ["#12"], ["#zzzzzz"], ["rgb(0,0,0)"]])(
		"rejects %s",
		(hex) => {
			expect(hexToRgba(hex, 1)).toBeNull();
		},
	);
});

describe("normaliseUiStyle", () => {
	it("keeps known styles and falls back to glass", () => {
		expect(normaliseUiStyle("glass")).toBe("glass");
		expect(normaliseUiStyle("classic")).toBe("classic");
		expect(normaliseUiStyle("neon")).toBe("glass");
		expect(normaliseUiStyle(null)).toBe("glass");
	});
});

describe("ambientColours", () => {
	it("always returns four colours", () => {
		expect(ambientColours(undefined)).toHaveLength(4);
		expect(ambientColours(undefined, false)).toHaveLength(4);
	});

	it("keeps the preset hue and lifts lightness in light mode", () => {
		expect(tuneAmbientColour("#00b300", false)).toMatch(/^hsl\(120 /);
		const lightness = (c) => Number(c.match(/(\d+)%\)$/)[1]);
		expect(
			lightness(tuneAmbientColour("#001a00", false)),
		).toBeGreaterThanOrEqual(56);
		expect(lightness(tuneAmbientColour("#00b4d8", true))).toBeLessThanOrEqual(
			50,
		);
	});

	it("falls back to blue for unparseable input", () => {
		expect(tuneAmbientColour("nope", true)).toBe("#3b82f6");
	});
});

describe("glassShellVars", () => {
	it("tints dark surfaces from the preset", () => {
		const vars = glassShellVars(true, {
			cardBg: "#1a1f3a",
			bgPrimary: "#0a0820",
		});
		expect(vars["--card-bg"]).toBe("rgba(26, 31, 58, 0.64)");
		expect(vars["--app-bg-primary"]).toBe("#0a0820");
	});

	it("gives dark buttons the same opaque fill as selects", () => {
		const vars = glassShellVars(true, { cardBg: "#1a1f3a" });
		expect(vars["--theme-button-bg"]).toBe(
			"color-mix(in srgb, var(--glass-surface-solid) 94%, #fff)",
		);
		expect(vars["--theme-button-hover"]).toBe(
			"color-mix(in srgb, var(--glass-surface-solid) 88%, #fff)",
		);
		expect(vars["--glass-surface-solid"]).toBe("rgba(26, 31, 58, 1)");
	});

	it("keeps light cards near-opaque whether or not blur is supported", () => {
		vi.stubGlobal("CSS", { supports: () => true });
		expect(glassShellVars(false)["--card-bg"]).toBe(
			"rgba(255, 255, 255, 0.88)",
		);
		expect(glassShellVars(false)["--card-bg-hover"]).toBe(
			"rgba(255, 255, 255, 0.94)",
		);
		expect(glassShellVars(false)["--sidebar-bg"]).toBe(
			"rgba(255, 255, 255, 0.8)",
		);
		vi.unstubAllGlobals();
	});

	it("falls back to near-opaque surfaces without backdrop-filter", () => {
		vi.stubGlobal("CSS", { supports: () => false });
		expect(glassShellVars(false)["--card-bg"]).toBe(
			"rgba(255, 255, 255, 0.88)",
		);
		expect(glassShellVars(false)["--sidebar-blur"]).toBe("none");
		vi.unstubAllGlobals();
	});
});

describe("clearShellVars", () => {
	it("removes every variable the shell sets on the root element", () => {
		const root = document.createElement("div");
		for (const [name, value] of Object.entries(glassShellVars(true, null))) {
			root.style.setProperty(name, value);
		}
		root.style.setProperty("--app-header-h", "56px");
		clearShellVars(root);
		expect(root.style.getPropertyValue("--theme-button-bg")).toBe("");
		expect(root.style.getPropertyValue("--glass-surface-solid")).toBe("");
		expect(root.style.getPropertyValue("--app-header-h")).toBe("56px");
	});
});
