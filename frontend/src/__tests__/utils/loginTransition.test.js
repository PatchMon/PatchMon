import { beforeEach, describe, expect, it } from "vitest";
import {
	clearShellEntrance,
	consumeShellEntrance,
	LOGIN_EXIT_MS,
	markShellEntrance,
} from "../../utils/loginTransition";

describe("loginTransition", () => {
	beforeEach(() => {
		sessionStorage.clear();
	});

	it("is off until a login marks it", () => {
		expect(consumeShellEntrance()).toBe(false);
	});

	it("survives a read so a double mount still sees it", () => {
		markShellEntrance();
		expect(consumeShellEntrance()).toBe(true);
		expect(consumeShellEntrance()).toBe(true);
	});

	it("is gone once cleared", () => {
		markShellEntrance();
		clearShellEntrance();
		expect(consumeShellEntrance()).toBe(false);
	});

	it("keeps the exit short enough to feel instant", () => {
		expect(LOGIN_EXIT_MS).toBeLessThanOrEqual(300);
	});
});
