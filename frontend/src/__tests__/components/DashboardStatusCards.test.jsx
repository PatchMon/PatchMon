import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import InventoryCard from "../../components/dashboard/InventoryCard";
import ServerStatusCard from "../../components/dashboard/ServerStatusCard";
import { serverHealthQuery } from "../../queries/pageQueries";
import { dashboardAPI, licenseAPI } from "../../utils/api";

const auth = vi.hoisted(() => ({ permissions: {} }));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ permissions: auth.permissions }),
}));

const show = (card) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>{card}</MemoryRouter>
		</QueryClientProvider>,
	);

const row = (label) => screen.getByText(label).parentElement;

afterEach(() => vi.unstubAllGlobals());

describe("InventoryCard", () => {
	it("shows the counts and links only to lists with the same hosts", async () => {
		vi.spyOn(dashboardAPI, "getHostCounts").mockResolvedValue({
			data: { total: 9, up: 5, stale: 1, down: 2, inactive: 0 },
		});
		show(
			<InventoryCard
				distribution={[
					{
						name: "Debian 12",
						os_type: "Debian",
						os_version: "12",
						count: 2,
					},
					{
						name: "Ubuntu 24.04",
						os_type: "Ubuntu",
						os_version: "24.04",
						count: 5,
					},
					{ name: "Arch ", os_type: "Arch", os_version: "", count: 1 },
				]}
			/>,
		);
		await waitFor(() => expect(row("Up")).toHaveTextContent("5"));
		expect(row("Stale")).toHaveTextContent("1");
		expect(row("Down")).toHaveTextContent("2");
		expect(
			screen.getAllByRole("link").map((l) => l.getAttribute("href")),
		).toEqual([
			"/hosts?filter=inactive",
			"/hosts?osFilter=ubuntu&osVersionFilter=24.04&showFilters=true",
			"/hosts?osFilter=debian&osVersionFilter=12&showFilters=true",
		]);
		expect(
			screen.getByRole("link", { name: "View 3 hosts not reporting" }),
		).toBeInTheDocument();
		expect(screen.getAllByRole("listitem")).toHaveLength(3);
	});

	it("shows no figure it does not have", async () => {
		vi.spyOn(dashboardAPI, "getHostCounts").mockRejectedValue(new Error("no"));
		show(<InventoryCard distribution={[]} />);
		expect(
			await screen.findByText(/Could not load the host counts/),
		).toBeInTheDocument();
		expect(row("Down")).toHaveTextContent("-");
		expect(
			screen.getByText("No operating system data yet."),
		).toBeInTheDocument();
	});
});

describe("ServerStatusCard", () => {
	const answer = (status, body) =>
		vi.stubGlobal(
			"fetch",
			vi.fn(async () => new Response(body, { status })),
		);
	let getStatus;

	beforeEach(() => {
		auth.permissions = {};
		getStatus = vi.spyOn(licenseAPI, "getStatus");
		getStatus.mockReset();
	});

	it("shows what a 503 says", async () => {
		answer(503, '{"status":"unhealthy","database":"ok","redis":"unhealthy"}');
		show(<ServerStatusCard />);
		await waitFor(() => expect(row("Redis")).toHaveTextContent("Unhealthy"));
		expect(row("Database")).toHaveTextContent("Healthy");
		expect(fetch.mock.calls[0][0]).toBe("/health?format=json");
		expect(getStatus).not.toHaveBeenCalled();
	});

	it.each([
		["the app page", 200, "<!doctype html>"],
		["an answer without the states", 503, '{"error":"upgrading"}'],
	])("says Unknown for %s", async (_, status, body) => {
		answer(status, body);
		show(<ServerStatusCard />);
		await waitFor(() => expect(row("Database")).toHaveTextContent("Unknown"));
		expect(row("Redis")).toHaveTextContent("Unknown");
	});

	it("says Unknown when the server cannot be reached", async () => {
		vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError("down")));
		show(<ServerStatusCard />);
		await waitFor(() => expect(row("Database")).toHaveTextContent("Unknown"));
	});

	it("shows the lookups to who manages the licence", async () => {
		answer(200, '{"status":"ok","database":"ok","redis":"ok"}');
		auth.permissions = { can_manage_license: true };
		getStatus.mockResolvedValue({
			data: {
				pools: [{ key: "pmvas_lookups_month", included: 2000, used: 500 }],
			},
		});
		show(<ServerStatusCard />);
		const bar = await screen.findByRole("progressbar");
		expect(bar).toHaveAttribute("aria-valuenow", "25");
		expect(screen.getByText("500 of 2,000")).toBeInTheDocument();
	});

	it.each([0, null, undefined])(
		"hides the lookups when %s are included",
		async (included) => {
			answer(200, '{"status":"ok","database":"ok","redis":"ok"}');
			auth.permissions = { can_manage_license: true };
			getStatus.mockResolvedValue({
				data: { pools: [{ key: "pmvas_lookups_month", included, used: 5 }] },
			});
			show(<ServerStatusCard />);
			await waitFor(() => expect(getStatus).toHaveBeenCalled());
			await waitFor(() => expect(row("Redis")).toHaveTextContent("Healthy"));
			expect(screen.queryByText("CVE lookups this month")).toBeNull();
		},
	);

	it("asks at most once a minute and not in a hidden tab", () => {
		expect(serverHealthQuery.refetchInterval).toBeGreaterThanOrEqual(60000);
		expect(serverHealthQuery.refetchIntervalInBackground).toBe(false);
	});
});
