import { renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useSingleFlight } from "../../components/policies/useSingleFlight";

describe("useSingleFlight", () => {
	it("ignores a second save until the first has settled", () => {
		const settle = [];
		const mutation = {
			mutate: vi.fn((_v, opts) => settle.push(opts.onSettled)),
		};
		const { result } = renderHook(() => useSingleFlight());
		result.current(mutation, 1);
		result.current(mutation, 2);
		expect(mutation.mutate).toHaveBeenCalledTimes(1);
		settle[0]();
		result.current(mutation, 3);
		expect(mutation.mutate).toHaveBeenCalledTimes(2);
		expect(mutation.mutate.mock.calls.map((c) => c[0])).toEqual([1, 3]);
	});
});
