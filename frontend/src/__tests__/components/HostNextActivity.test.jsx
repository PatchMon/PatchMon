import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import HostNextActivity from "../../components/host/HostNextActivity";
import { patchingAPI } from "../../utils/patchingApi";

vi.mock("../../utils/patchingApi", () => ({
	patchingAPI: { getNextActivity: vi.fn() },
}));

const show = (answer, onOpenPolicy) => {
	patchingAPI.getNextActivity.mockImplementation(answer);
	return render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<HostNextActivity hostId="h1" onOpenPolicy={onOpenPolicy} />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

afterEach(() => {
	vi.useRealTimers();
	vi.clearAllMocks();
});

describe("HostNextActivity", () => {
	it("links a run", async () => {
		show(() => Promise.resolve({ kind: "approval", run_id: "r1" }));
		expect(
			await screen.findByRole("link", {
				name: "Next: patch run waiting for approval",
			}),
		).toHaveAttribute("href", "/patching/runs/r1");
	});

	it("links a reboot to the host's reboots", async () => {
		show(() => Promise.resolve({ kind: "reboot" }), vi.fn());
		expect(
			await screen.findByRole("link", {
				name: "Next: reboot waiting to start",
			}),
		).toHaveAttribute("href", "/?tab=activity&type=reboot&since=all");
	});

	it("opens the policy, and is plain text where there is no policy page", async () => {
		const open = vi.fn();
		const answer = () => Promise.resolve({ kind: "available" });
		const { unmount } = show(answer, open);
		fireEvent.click(await screen.findByRole("button"));
		expect(open).toHaveBeenCalledTimes(1);
		unmount();
		show(answer);
		expect(
			await screen.findByText("Next: patching when updates are available"),
		).toBeVisible();
		expect(screen.queryByRole("button")).toBeNull();
	});

	it("says when it does not know, instead of nothing planned", async () => {
		show(() => Promise.reject(new Error("500")));
		expect(await screen.findByText("Next: could not be loaded")).toBeVisible();
	});

	it("shows nothing to a client who is not told about the policy", async () => {
		const { container } = show(() => Promise.resolve({ kind: "unknown" }));
		await act(() => Promise.resolve());
		expect(container).toBeEmptyDOMElement();
	});

	it("asks again after a minute, not sooner", async () => {
		vi.useFakeTimers();
		show(() => Promise.resolve({ kind: "none" }));
		await act(() => vi.advanceTimersByTimeAsync(59_000));
		expect(patchingAPI.getNextActivity).toHaveBeenCalledTimes(1);
		await act(() => vi.advanceTimersByTimeAsync(2_000));
		expect(patchingAPI.getNextActivity).toHaveBeenCalledTimes(2);
	});
});
