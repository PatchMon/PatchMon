import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const getRuns = vi.fn();

vi.mock("../../utils/patchingApi", () => ({
	patchingAPI: { getRuns: (...args) => getRuns(...args) },
}));

const { default: RunsNeedYou, needsYouCounts } = await import(
	"../../components/patching/RunsNeedYou"
);

const now = Date.now();

describe("RunsNeedYou", () => {
	afterEach(() => getRuns.mockReset());

	it("counts only runs the viewer can approve and failures from the last day", () => {
		expect(
			needsYouCounts(
				[
					{ approval: { can_approve: true } },
					{ approval: { can_approve: false } },
					{},
				],
				[
					{ completed_at: new Date(now - 60_000).toISOString() },
					{ completed_at: new Date(now - 2 * 86_400_000).toISOString() },
				],
				now,
			),
		).toEqual({ approve: 1, failed: 1 });
	});

	it("asks the server for each group by status list and opens a group", async () => {
		getRuns.mockImplementation(({ status }) =>
			Promise.resolve({
				runs: status.startsWith("pending_approval")
					? [
							{ id: "a", approval: { can_approve: true } },
							{ id: "b", approval: { can_approve: true } },
						]
					: [{ id: "c", completed_at: new Date().toISOString() }],
			}),
		);
		const onShowGroup = vi.fn();
		render(
			<QueryClientProvider
				client={
					new QueryClient({ defaultOptions: { queries: { retry: false } } })
				}
			>
				<RunsNeedYou onShowGroup={onShowGroup} />
			</QueryClientProvider>,
		);
		fireEvent.click(
			await screen.findByRole("button", {
				name: "2 runs are waiting for your approval",
			}),
		);
		expect(onShowGroup.mock.calls[0][0].id).toBe("approval");
		expect(
			screen.getByRole("button", { name: "1 run failed in the last 24 hours" }),
		).toBeInTheDocument();
		await waitFor(() =>
			expect(getRuns).toHaveBeenCalledWith(
				expect.objectContaining({
					status: "pending_approval,validated,pending_validation",
				}),
			),
		);
		expect(getRuns).toHaveBeenCalledWith(
			expect.objectContaining({
				status: "failed,timed_out,agent_disconnected",
			}),
		);
	});

	it("renders nothing when nothing needs the viewer", async () => {
		getRuns.mockResolvedValue({ runs: [] });
		const { container } = render(
			<QueryClientProvider client={new QueryClient()}>
				<RunsNeedYou onShowGroup={vi.fn()} />
			</QueryClientProvider>,
		);
		await waitFor(() => expect(getRuns).toHaveBeenCalledTimes(2));
		expect(container).toBeEmptyDOMElement();
	});
});
