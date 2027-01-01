import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { QueuedStatusBadge } from "../../components/QueuedStatusBadge";

beforeEach(() => {
	vi.useFakeTimers({ now: new Date("2026-12-31T10:00:00Z") });
});

afterEach(() => {
	vi.useRealTimers();
});

describe("QueuedStatusBadge", () => {
	it("counts down every badge with one timer and stops it with the last", () => {
		const { rerender, unmount } = render(
			<>
				<QueuedStatusBadge scheduledAt="2026-12-31T10:00:03Z" label="A" />
				<QueuedStatusBadge scheduledAt="2026-12-31T10:01:01Z" label="B" />
				<QueuedStatusBadge label="C" />
			</>,
		);
		expect(vi.getTimerCount()).toBe(1);
		expect(screen.getByText("(in 3 s)")).toBeInTheDocument();
		expect(screen.getByText("(in 1 min)")).toBeInTheDocument();
		act(() => vi.advanceTimersByTime(2000));
		expect(screen.getByText("(in 1 s)")).toBeInTheDocument();
		expect(screen.getByText("(in 59 s)")).toBeInTheDocument();
		act(() => vi.advanceTimersByTime(1000));
		expect(screen.getByText("(soon)")).toBeInTheDocument();

		rerender(<QueuedStatusBadge label="C" />);
		expect(vi.getTimerCount()).toBe(0);
		expect(screen.getByText("C")).toBeInTheDocument();

		rerender(<QueuedStatusBadge scheduledAt="2026-12-31T10:00:13Z" />);
		expect(vi.getTimerCount()).toBe(1);
		expect(screen.getByText("(in 10 s)")).toBeInTheDocument();
		unmount();
		expect(vi.getTimerCount()).toBe(0);
	});
});
