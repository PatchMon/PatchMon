import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const getRunsNeedingYou = vi.fn();
const getRuns = vi.fn();

vi.mock("../../utils/patchingApi", () => ({
	patchingAPI: {
		getRunsNeedingYou: (...args) => getRunsNeedingYou(...args),
		getRuns: (...args) => getRuns(...args),
	},
}));

const { default: RunsNeedYou, needsYouCounts } = await import(
	"../../components/patching/RunsNeedYou"
);

const renderIt = (onShowGroup = vi.fn()) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<RunsNeedYou onShowGroup={onShowGroup} />
		</QueryClientProvider>,
	);

describe("RunsNeedYou", () => {
	afterEach(() => {
		getRunsNeedingYou.mockReset();
		getRuns.mockReset();
	});

	it("reads the server's counts and treats anything missing as zero", () => {
		expect(needsYouCounts({ approve: 2, failed: 1 })).toEqual({
			approve: 2,
			failed: 1,
		});
		expect(needsYouCounts(undefined)).toEqual({ approve: 0, failed: 0 });
	});

	it("asks the server for the counts only and opens a group", async () => {
		getRunsNeedingYou.mockResolvedValue({ approve: 2, failed: 1 });
		const onShowGroup = vi.fn();
		renderIt(onShowGroup);
		fireEvent.click(
			await screen.findByRole("button", {
				name: "2 runs are waiting for your approval",
			}),
		);
		expect(onShowGroup.mock.calls[0][0].id).toBe("approval");
		fireEvent.click(
			screen.getByRole("button", {
				name: "1 run or dry run failed in the last 24 hours",
			}),
		);
		expect(onShowGroup.mock.calls[1][0].id).toBe("failed");
		expect(getRunsNeedingYou).toHaveBeenCalledTimes(1);
		expect(getRuns).not.toHaveBeenCalled();
	});

	it("renders nothing when nothing needs the viewer", async () => {
		getRunsNeedingYou.mockResolvedValue({ approve: 0, failed: 0 });
		const { container } = renderIt();
		await waitFor(() => expect(getRunsNeedingYou).toHaveBeenCalledTimes(1));
		expect(container).toBeEmptyDOMElement();
	});
});
