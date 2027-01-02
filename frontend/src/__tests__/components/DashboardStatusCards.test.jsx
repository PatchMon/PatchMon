import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import InventoryCard from "../../components/dashboard/InventoryCard";
import ServerStatusCard from "../../components/dashboard/ServerStatusCard";
import {
	serverHealthQuery,
	serverStatusQuery,
} from "../../queries/pageQueries";
import { dashboardAPI, licenseAPI, serverStatusAPI } from "../../utils/api";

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
const block = (label) => row(label).parentElement;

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
	const HEALTHY = '{"status":"ok","database":"ok","redis":"ok"}';
	const FIGURES = {
		available: true,
		version: "2.2.1",
		uptime_seconds: 3 * 86400 + 50,
		update: { state: "current", latest_version: "2.2.1" },
		database: { response_ms: 0.4, size_bytes: 3650722201 },
		redis: { response_ms: 2.2, used_memory_bytes: 14680064 },
	};
	let getStatus;
	let getFigures;

	beforeEach(() => {
		auth.permissions = {};
		getFigures = vi.spyOn(serverStatusAPI, "get");
		getFigures.mockReset();
		getFigures.mockResolvedValue({ data: FIGURES });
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

	it("shows the figures to who manages the settings", async () => {
		answer(200, HEALTHY);
		auth.permissions = { can_manage_settings: true };
		show(<ServerStatusCard />);
		await screen.findByText("PatchMon server");
		await waitFor(() => expect(row("Redis")).toHaveTextContent("Healthy"));
		expect(block("PatchMon server")).toHaveTextContent(
			"Version 2.2.1, running for 3 days",
		);
		expect(screen.getByRole("link", { name: "Up to date" })).toHaveAttribute(
			"href",
			"/settings/server-version",
		);
		expect(block("Database")).toHaveTextContent(
			"Answers in under 1 ms, 3.4 GB in size",
		);
		expect(block("Redis")).toHaveTextContent(
			"Answers in 2 ms, 14 MB of memory used",
		);
	});

	it.each([
		[
			{ state: "available", latest_version: "2.2.2" },
			"Update available: 2.2.2",
		],
		[{ state: "not_checked", latest_version: null }, "Not checked"],
		[undefined, "Not checked"],
	])("says what the version check found: %j", async (update, text) => {
		answer(200, HEALTHY);
		auth.permissions = { can_manage_settings: true };
		getFigures.mockResolvedValue({ data: { ...FIGURES, update } });
		show(<ServerStatusCard />);
		expect(await screen.findByRole("link", { name: text })).toBeVisible();
	});

	it("leaves out what the server could not read", async () => {
		answer(200, HEALTHY);
		auth.permissions = { can_manage_settings: true };
		getFigures.mockResolvedValue({
			data: {
				...FIGURES,
				database: { response_ms: 3, size_bytes: null },
				redis: { response_ms: null, used_memory_bytes: null },
			},
		});
		show(<ServerStatusCard />);
		await screen.findByText("Answers in 3 ms");
		expect(block("Redis").textContent).toMatch(/^Redis(Healthy|Checking)$/);
	});

	it.each([
		["fill the card with all figures", true],
		["stay at the top without them", false],
	])("lets the rows %s", async (_name, can_manage_settings) => {
		answer(200, HEALTHY);
		auth.permissions = { can_manage_settings };
		show(<ServerStatusCard />);
		if (can_manage_settings) await screen.findByText("PatchMon server");
		await waitFor(() => expect(row("Redis")).toHaveTextContent("Healthy"));
		expect(block("Redis").classList.contains("flex-1")).toBe(
			can_manage_settings,
		);
	});

	it("does not ask for the figures without that permission", async () => {
		answer(200, HEALTHY);
		show(<ServerStatusCard />);
		await waitFor(() => expect(row("Redis")).toHaveTextContent("Healthy"));
		expect(getFigures).not.toHaveBeenCalled();
		expect(screen.queryByText("PatchMon server")).toBeNull();
	});

	it("shows only the health where the server is shared", async () => {
		answer(200, HEALTHY);
		auth.permissions = { can_manage_settings: true };
		getFigures.mockResolvedValue({ data: { available: false } });
		show(<ServerStatusCard />);
		await waitFor(() => expect(getFigures).toHaveBeenCalled());
		await waitFor(() => expect(row("Redis")).toHaveTextContent("Healthy"));
		expect(screen.queryByText("PatchMon server")).toBeNull();
		expect(screen.queryByText(/Answers in/)).toBeNull();
		expect(
			serverStatusQuery.refetchInterval({
				state: { data: { available: false } },
			}),
		).toBe(false);
	});

	it("asks at most once a minute and not in a hidden tab", () => {
		expect(
			serverStatusQuery.refetchInterval({ state: {} }),
		).toBeGreaterThanOrEqual(60000);
		expect(serverStatusQuery.refetchIntervalInBackground).toBe(false);
		expect(serverHealthQuery.refetchInterval).toBeGreaterThanOrEqual(60000);
		expect(serverHealthQuery.refetchIntervalInBackground).toBe(false);
	});
});
