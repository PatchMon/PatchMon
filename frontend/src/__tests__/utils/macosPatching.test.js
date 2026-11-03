import { describe, expect, it } from "vitest";
import {
	DEFAULT_MACOS_SCOPE,
	isMacOSScopeValid,
	macosPatchAllSummary,
	normaliseMacOSScope,
} from "../../utils/macosPatching";

describe("macOS patch scope", () => {
	it("defaults to every source and is valid", () => {
		expect(isMacOSScopeValid(DEFAULT_MACOS_SCOPE)).toBe(true);
	});

	it("requires at least one source", () => {
		expect(
			isMacOSScopeValid({
				formulae: false,
				casks: false,
				app_store: false,
				system_updates: false,
			}),
		).toBe(false);
		expect(isMacOSScopeValid({ app_store: true })).toBe(true);
	});

	it("normalises to the four boolean keys", () => {
		expect(normaliseMacOSScope({ casks: 1, extra: true })).toEqual({
			formulae: false,
			casks: true,
			app_store: false,
			system_updates: false,
		});
	});

	it("summarises the chosen sources", () => {
		expect(macosPatchAllSummary({ formulae: true })).toMatch(
			/^Updates Homebrew formulae\./,
		);
		expect(
			macosPatchAllSummary({ formulae: true, casks: true, app_store: true }),
		).toMatch(
			/^Updates Homebrew formulae, Homebrew casks and App Store apps\./,
		);
		expect(macosPatchAllSummary({})).toMatch(/^Nothing selected/);
	});
});
