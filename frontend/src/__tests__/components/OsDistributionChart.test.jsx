import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { describe, expect, it } from "vitest";
import OsDistributionChart from "../../components/dashboard/OsDistributionChart";

const data = [
	{ os_type: "Ubuntu", os_version: "24.04", count: 2481 },
	{ os_type: "Ubuntu", os_version: "22.04", count: 1000 },
	{ os_type: "Debian GNU/Linux", os_version: "12", count: 519 },
];

const Where = () => {
	const loc = useLocation();
	return <div data-testid="where">{`${loc.pathname}${loc.search}`}</div>;
};

const renderChart = (props = {}) =>
	render(
		<MemoryRouter initialEntries={["/"]}>
			<Routes>
				<Route
					path="/"
					element={<OsDistributionChart distribution={data} {...props} />}
				/>
				<Route path="/hosts" element={<Where />} />
			</Routes>
		</MemoryRouter>,
	);

describe("OsDistributionChart", () => {
	it("gives each segment an accessible name and a hosts link", () => {
		renderChart();
		const link = screen.getByRole("link", {
			name: "24.04: 2,481 hosts (62.0%), view hosts",
		});
		expect(link.getAttribute("title")).toBe("24.04: 2,481 hosts (62.0%)");
		expect(link.getAttribute("href")).toBe(
			"/hosts?osFilter=ubuntu&osVersionFilter=24.04&showFilters=true",
		);
	});

	it("links the family label to the whole family", () => {
		renderChart();
		const link = screen.getByRole("link", {
			name: /^Debian GNU\/Linux: 519 hosts/,
		});
		expect(link.getAttribute("href")).toBe(
			"/hosts?osFilter=debian+gnu%2Flinux&showFilters=true",
		);
	});

	it("navigates to the family when the bar frame is clicked", () => {
		const { container } = renderChart();
		const frame = container.querySelector('[role="presentation"]');
		fireEvent.click(frame);
		expect(screen.getByTestId("where").textContent).toBe(
			"/hosts?osFilter=ubuntu&showFilters=true",
		);
	});

	it("shows Other when families exceed the limit", () => {
		renderChart({
			maxFamilies: 1,
			distribution: [
				...data,
				{ os_type: "FreeBSD", os_version: "14.3", count: 4 },
			],
		});
		expect(screen.getByText("Other")).toBeTruthy();
	});
});
