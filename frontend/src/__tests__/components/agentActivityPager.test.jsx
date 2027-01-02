import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Link, MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { getHostActivity } = vi.hoisted(() => ({ getHostActivity: vi.fn() }));
vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	return {
		...actual,
		dashboardAPI: { ...actual.dashboardAPI, getHostActivity },
	};
});
vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));

import AgentActivityTab from "../../pages/hostdetail/AgentActivityTab";

const rowsAt = (offset, total) =>
	Array.from({ length: Math.max(0, Math.min(50, total - offset)) }, (_, i) => ({
		kind: "report",
		id: `r${offset + i}`,
		type: "ping",
		status: "success",
		occurred_at: "2026-12-30T10:00:00Z",
		sections_sent: [],
		sections_unchanged: [],
	}));

const serve = (totalFor) =>
	getHostActivity.mockImplementation((_host, params) => {
		const total = totalFor(params);
		return Promise.resolve({
			data: { stats: {}, items: rowsAt(params.offset, total), total },
		});
	});

const Address = () => (
	<output data-testid="address">{useLocation().search}</output>
);

const open = (search) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter initialEntries={[`/hosts/h1${search}`]}>
				<AgentActivityTab hostId="h1" />
				<Address />
				<Link to="/hosts/h1?page=4">All, page 4</Link>
			</MemoryRouter>
		</QueryClientProvider>,
	);

const offsets = () => getHostActivity.mock.calls.map(([, p]) => p.offset);
const settle = () => new Promise((resolve) => setTimeout(resolve, 100));

describe("Agent Activity pager", () => {
	beforeEach(() => {
		getHostActivity.mockReset();
	});

	it("goes to the last page once when the page is past the end", async () => {
		serve(() => 60);
		open("?tab=activity&page=9");
		expect(await screen.findByText("51-60 of 60")).toBeInTheDocument();
		expect(screen.getByText("Page 2 of 2")).toBeInTheDocument();
		expect(screen.getByTestId("address")).toHaveTextContent(
			"?tab=activity&page=2",
		);
		await settle();
		expect(offsets()).toEqual([400, 50]);
	});

	it("goes to page 1 when nothing is left", async () => {
		serve(() => 0);
		open("?tab=activity&page=3");
		await waitFor(() =>
			expect(screen.getByTestId("address")).toHaveTextContent(
				/^\?tab=activity$/,
			),
		);
		expect(await screen.findByText("No activity to show")).toBeInTheDocument();
		await settle();
		expect(offsets()).toEqual([100, 0]);
		expect(screen.queryByTitle("Previous page")).toBeNull();
	});

	it("follows rows that disappear while paging", async () => {
		let total = 120;
		serve(() => total);
		open("?page=2");
		await screen.findByText("51-100 of 120");
		total = 40;
		fireEvent.click(screen.getByTitle("Next page"));
		expect(await screen.findByText("1-40 of 40")).toBeInTheDocument();
		await settle();
		expect(offsets()).toEqual([50, 100, 0]);
	});

	it("keeps a valid page while the total of another filter is still shown", async () => {
		serve((params) => (params.direction === "in" ? 10 : 500));
		open("?direction=in");
		await screen.findByText("1-10 of 10");
		fireEvent.click(screen.getByText("All, page 4"));
		await screen.findByText("151-200 of 500");
		await settle();
		expect(offsets()).toEqual([0, 150]);
		expect(screen.getByTestId("address")).toHaveTextContent("?page=4");
	});

	it("keeps the pager on an empty page when there are other pages", async () => {
		getHostActivity.mockImplementation((_host, params) =>
			Promise.resolve({
				data: {
					stats: {},
					items: params.offset === 50 ? [] : rowsAt(params.offset, 60),
					total: 60,
				},
			}),
		);
		open("?page=2");
		expect(
			await screen.findByText("No activity on this page"),
		).toBeInTheDocument();
		expect(screen.getByText("0 of 60")).toBeInTheDocument();
		fireEvent.click(screen.getByTitle("Previous page"));
		expect(await screen.findByText("1-50 of 60")).toBeInTheDocument();
	});

	it("shows no pager when there is no activity", async () => {
		serve(() => 0);
		open("");
		expect(await screen.findByText("No activity to show")).toBeInTheDocument();
		expect(screen.queryByTitle("Previous page")).toBeNull();
	});
});
