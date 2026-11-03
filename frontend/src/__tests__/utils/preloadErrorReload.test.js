import { describe, expect, it, vi } from "vitest";
import {
	handlePreloadError,
	PRELOAD_RELOAD_KEY,
} from "../../utils/preloadErrorReload";

const memoryStorage = (initial = {}) => {
	const data = { ...initial };
	return {
		getItem: (key) => (key in data ? data[key] : null),
		setItem: (key, value) => {
			data[key] = value;
		},
		data,
	};
};

const makeEvent = () => ({ preventDefault: vi.fn() });

describe("handlePreloadError", () => {
	it("reloads once and records the time", () => {
		const storage = memoryStorage();
		const reload = vi.fn();
		const event = makeEvent();
		expect(
			handlePreloadError(event, { storage, now: () => 50_000, reload }),
		).toBe(true);
		expect(event.preventDefault).toHaveBeenCalled();
		expect(reload).toHaveBeenCalledTimes(1);
		expect(storage.data[PRELOAD_RELOAD_KEY]).toBe("50000");
	});

	it("does not reload again within 10 seconds", () => {
		const storage = memoryStorage({ [PRELOAD_RELOAD_KEY]: "50000" });
		const reload = vi.fn();
		const event = makeEvent();
		expect(
			handlePreloadError(event, { storage, now: () => 55_000, reload }),
		).toBe(false);
		expect(event.preventDefault).not.toHaveBeenCalled();
		expect(reload).not.toHaveBeenCalled();
	});

	it("reloads again after the window", () => {
		const storage = memoryStorage({ [PRELOAD_RELOAD_KEY]: "50000" });
		const reload = vi.fn();
		expect(
			handlePreloadError(makeEvent(), { storage, now: () => 61_000, reload }),
		).toBe(true);
		expect(reload).toHaveBeenCalledTimes(1);
	});

	it("leaves the error alone when storage is unavailable", () => {
		const storage = {
			getItem: () => {
				throw new Error("blocked");
			},
			setItem: () => {
				throw new Error("blocked");
			},
		};
		const reload = vi.fn();
		const event = makeEvent();
		expect(handlePreloadError(event, { storage, now: () => 1, reload })).toBe(
			false,
		);
		expect(event.preventDefault).not.toHaveBeenCalled();
		expect(reload).not.toHaveBeenCalled();
	});
});
