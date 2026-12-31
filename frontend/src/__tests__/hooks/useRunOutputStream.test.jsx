import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useRunOutputStream } from "../../hooks/useRunOutputStream";
import { tailOutput } from "../../utils/patchRun";
import { FakeSocket } from "../helpers/fakeSocket";

vi.stubGlobal("WebSocket", FakeSocket);

const follow = (props) =>
	renderHook(({ id, ...opts }) => useRunOutputStream(id, opts), {
		initialProps: { id: "r1", enabled: true, ...props },
	});

describe("useRunOutputStream", () => {
	beforeEach(() => {
		FakeSocket.instances = [];
	});

	it("keeps the buffer when the run is no longer live, and empties it for another run", () => {
		const { result, rerender } = follow();
		const [first] = FakeSocket.instances;
		act(() => {
			first.open();
			first.emit({ type: "snapshot", shell_output: "a" });
			first.emit({ type: "chunk", chunk: "b" });
		});
		expect(result.current).toMatchObject({ output: "ab", isOpen: true });
		rerender({ id: "r1", enabled: false });
		expect(first.closed).toBe(true);
		expect(result.current).toMatchObject({
			output: "ab",
			isOpen: false,
			hasFailed: false,
		});
		rerender({ id: "r2", enabled: true });
		act(() => first.emit({ type: "chunk", chunk: "late" }));
		expect(result.current.output).toBe("");
	});

	it("keeps only the newest output within the limit", () => {
		const { result } = follow({ limit: 1000 });
		act(() => {
			for (let i = 0; i < 500; i++) {
				FakeSocket.instances[0].emit({ type: "chunk", chunk: `line ${i}\n` });
			}
		});
		expect(result.current.output.length).toBeLessThan(1100);
		expect(result.current.output).toMatch(
			/^\[Earlier output is shown when the run ends\]\nline \d+\n/,
		);
		expect(result.current.output.endsWith("line 499\n")).toBe(true);
	});

	it("keeps everything without a limit", () => {
		expect(tailOutput("x".repeat(5000))).toHaveLength(5000);
	});
});
