import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import {
	AlertResponderWorkload,
	AlertStatusBoxes,
	AlertsByType,
	AlertVolumeTrend,
	RecentAlerts,
} from "../../components/alerting/widgets";

const charts = vi.hoisted(() => ({}));
vi.mock("react-chartjs-2", () => {
	const chart = (name) => (props) => {
		charts[name] = props.data;
		return null;
	};
	return {
		Bar: chart("bar"),
		Line: chart("line"),
		Doughnut: chart("doughnut"),
	};
});
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isDark: false, isGlass: false }),
	useThemeOptional: () => null,
}));

const day = (n, created, resolved) => ({
	day: `2026-12-${String(n).padStart(2, "0")}`,
	created,
	resolved,
	critical: created,
	error: 0,
	warning: 0,
	informational: 0,
});
const overview = {
	days: Array.from({ length: 30 }, (_, i) => day(i + 1, i * 1000, i)),
	by_type: [
		{ type: "server_update", count: 40000 },
		{ type: "host_down", count: 12 },
	],
	open_by_assignee: [
		{ user_id: "", count: 31000 },
		{ user_id: "u1", count: 9000 },
	],
	recent: [
		{
			id: "a1",
			title: "Newest alert",
			severity: "critical",
			created_at: "2026-12-26T10:00:00Z",
		},
	],
};
const show = (node) => render(<MemoryRouter>{node}</MemoryRouter>);

describe("alert widgets", () => {
	it("show the counts of the server", () => {
		show(<AlertVolumeTrend overview={overview} />);
		expect(charts.line.datasets[0].data).toEqual([
			23000, 24000, 25000, 26000, 27000, 28000, 29000,
		]);
		expect(charts.line.datasets[1].data.at(-1)).toBe(29);
		show(<AlertsByType overview={overview} />);
		expect(charts.bar.datasets[0].data).toEqual([40000, 12]);
		show(<RecentAlerts overview={overview} />);
		expect(screen.getByText("Newest alert")).toBeInTheDocument();
		show(
			<AlertResponderWorkload
				overview={overview}
				users={[{ id: "u1", first_name: "Sam", last_name: "Lee" }]}
			/>,
		);
		expect(screen.getByText("Sam Lee")).toBeInTheDocument();
		expect(screen.getByText("31000")).toBeInTheDocument();
		show(<AlertStatusBoxes stats={{ critical: 3 }} overview={overview} />);
		expect(screen.getByText("29")).toBeInTheDocument();
	});

	it("render before the numbers are there", () => {
		for (const Widget of [
			AlertVolumeTrend,
			AlertsByType,
			RecentAlerts,
			AlertResponderWorkload,
			AlertStatusBoxes,
		])
			show(<Widget />);
	});
});
