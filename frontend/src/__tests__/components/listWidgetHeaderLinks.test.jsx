import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

const { getActiveScans } = vi.hoisted(() => ({ getActiveScans: vi.fn() }));
vi.mock("../../utils/complianceApi", () => ({
	complianceAPI: { getActiveScans },
}));

import AlertResponderWorkload from "../../components/alerting/widgets/AlertResponderWorkload";
import RecentAlerts from "../../components/alerting/widgets/RecentAlerts";
import ActiveBenchmarkScans from "../../components/compliance/widgets/ActiveBenchmarkScans";
import PatchingActivePolicies from "../../components/patching/widgets/PatchingActivePolicies";
import PatchingRecentRuns from "../../components/patching/widgets/PatchingRecentRuns";

const at = "2026-12-30T10:00:00Z";
const list = (n, make) => Array.from({ length: n }, (_, i) => make(i));
const run = (i) => ({
	id: `run${i}`,
	host_id: `h${i}`,
	hosts: { friendly_name: `host-${i}` },
	status: "running",
	created_at: at,
});
const scan = (i) => ({
	id: `s${i}`,
	hostId: `h${i}`,
	hostName: `host-${i}`,
	profileType: "openscap",
	startedAt: at,
});

const Target = () => {
	const { pathname, search, state } = useLocation();
	return (
		<output data-testid="target">
			{JSON.stringify({ to: pathname + search, state })}
		</output>
	);
};

const show = (node) =>
	render(
		<QueryClientProvider
			client={
				new QueryClient({ defaultOptions: { queries: { retry: false } } })
			}
		>
			<MemoryRouter>
				<Routes>
					<Route path="/" element={node} />
					<Route path="*" element={<Target />} />
				</Routes>
			</MemoryRouter>
		</QueryClientProvider>,
	);

const expectHeaderLink = (title, label, to, state = null) => {
	const header = screen.getByRole("heading", { name: title }).parentElement;
	const link = within(header).getByRole("link", { name: label });
	expect(screen.getAllByRole("link", { name: /^View / })).toEqual([link]);
	fireEvent.click(link);
	expect(JSON.parse(screen.getByTestId("target").textContent)).toEqual({
		to,
		state,
	});
};

const ALERTS = ["View all alerts", "/reporting?tab=alerts"];
const RUNS = ["View all runs", "/patching?tab=runs"];
const alert = { id: "a1", title: "Disk", severity: "error", created_at: at };

describe("list widget header links", () => {
	beforeEach(() => {
		getActiveScans.mockReset();
	});

	it.each([
		["Recent Alerts", ALERTS, <RecentAlerts key="w" />],
		[
			"Recent Alerts",
			ALERTS,
			<RecentAlerts key="w" overview={{ recent: [alert] }} />,
		],
		["Responder Workload", ALERTS, <AlertResponderWorkload key="w" />],
		[
			"Responder Workload",
			ALERTS,
			<AlertResponderWorkload
				key="w"
				overview={{ open_by_assignee: [{ user_id: "u1", count: 3 }] }}
			/>,
		],
		["Recent Runs", RUNS, <PatchingRecentRuns key="w" />],
		[
			"Recent Runs",
			RUNS,
			<PatchingRecentRuns key="w" data={{ recent_runs: list(2, run) }} />,
		],
		["Active Runs", RUNS, <PatchingActivePolicies key="w" />],
		[
			"Active Runs",
			["View all 7 active runs", RUNS[1]],
			<PatchingActivePolicies key="w" data={{ active_runs: list(7, run) }} />,
		],
	])("%s: %s", (title, [label, to], node) => {
		show(node);
		expectHeaderLink(title, label, to);
	});

	const HOSTS = ["/compliance", { complianceTab: "hosts" }];

	it.each([
		["loading", () => new Promise(() => {}), "View compliance hosts", null],
		[
			"empty",
			() => Promise.resolve({ data: { activeScans: [] } }),
			"View compliance hosts",
			"No scans currently running",
		],
		[
			"failed",
			() => Promise.reject(new Error("no answer")),
			"View compliance hosts",
			/no answer/,
		],
		[
			"filled",
			() => Promise.resolve({ data: { activeScans: list(7, scan) } }),
			"View all 7 scans",
			"host-0",
		],
	])("Active Benchmark Scans while %s", async (_state, answer, label, text) => {
		getActiveScans.mockImplementation(answer);
		show(<ActiveBenchmarkScans />);
		if (text) await screen.findByText(text);
		expectHeaderLink("Active Benchmark Scans", label, ...HOSTS);
	});
});
