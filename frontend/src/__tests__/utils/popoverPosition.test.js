import { afterEach, describe, expect, it, vi } from "vitest";
import {
	clampHorizontally,
	contentLeftEdge,
} from "../../utils/popoverPosition";

describe("clampHorizontally", () => {
	afterEach(() => vi.unstubAllGlobals());

	it("keeps a popover inside the window", () => {
		vi.stubGlobal("innerWidth", 1100);
		expect(clampHorizontally(-50, 288)).toBe(8);
		expect(clampHorizontally(1000, 288)).toBe(1100 - 288 - 8);
		expect(clampHorizontally(400, 288)).toBe(400);
	});

	it("keeps a popover right of the content edge so the sidebar never covers it", () => {
		vi.stubGlobal("innerWidth", 1440);
		expect(clampHorizontally(124, 288, 216)).toBe(224);
		expect(clampHorizontally(600, 288, 216)).toBe(600);
	});
});

describe("contentLeftEdge", () => {
	it("is the left edge of the main element holding the trigger", () => {
		const main = document.createElement("main");
		const trigger = document.createElement("button");
		main.appendChild(trigger);
		document.body.appendChild(main);
		main.getBoundingClientRect = () => ({ left: 216 });
		expect(contentLeftEdge(trigger)).toBe(216);
		main.remove();
	});

	it("is zero outside a main element or without a trigger", () => {
		const loose = document.createElement("button");
		document.body.appendChild(loose);
		expect(contentLeftEdge(loose)).toBe(0);
		expect(contentLeftEdge(null)).toBe(0);
		loose.remove();
	});
});
