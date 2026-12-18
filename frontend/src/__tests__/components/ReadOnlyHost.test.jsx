import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import HostStatusPills from "../../components/HostStatusPills";
import ReadOnlyHostBanner, {
	hostRemovalDate,
} from "../../components/host/ReadOnlyHostBanner";
import { HostTableRow } from "../../components/hosts/HostRows";
import { readOnlyHostsMessage } from "../../components/licence/ReadOnlyHostsBanner";
import { readOnlyHostsQuery } from "../../queries/pageQueries";
import { isReadOnlyHost, readOnlyTooltip } from "../../utils/hostStatus";
import { hostStatusSentence } from "../../utils/hostStatusSentence";
import { hostsToCsv } from "../../utils/hostsExport";

const now = new Date().toISOString();
const working = {
	id: "h1",
	api_id: "api-1",
	friendly_name: "web-01",
	status: "active",
	last_update: now,
};
const readOnly = { ...working, read_only_at: "2026-12-01T09:00:00Z" };

const renderWithSummary = (ui, summary) => {
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false, staleTime: Infinity } },
	});
	client.setQueryData(readOnlyHostsQuery.queryKey, summary);
	return render(
		<QueryClientProvider client={client}>{ui}</QueryClientProvider>,
	);
};

describe("read-only host helpers", () => {
	it("flags only hosts with a read-only time", () => {
		expect(isReadOnlyHost(working)).toBe(false);
		expect(isReadOnlyHost(null)).toBe(false);
		expect(isReadOnlyHost(readOnly)).toBe(true);
	});

	it("explains what read-only means and how the host returns", () => {
		const text = readOnlyTooltip(readOnly, () => "2 weeks ago");
		expect(text).toContain("Read-only since 2 weeks ago");
		expect(text).toContain("host limit is exceeded");
		expect(text).toContain("returns to service");
		expect(readOnlyTooltip(working, () => "x")).toBe("");
	});

	it("leads the status sentence with the read-only state", () => {
		expect(
			hostStatusSentence({ host: readOnly, wsStatus: { connected: false } }),
		).toBe(
			"web-01 is read-only because your plan's host limit is exceeded; its data is from its last accepted report.",
		);
	});

	it("exports the read-only state instead of a reporting state", () => {
		const csv = hostsToCsv(
			[readOnly],
			[
				{ id: "status", label: "Status" },
				{ id: "ws_status", label: "Connection" },
			],
			{ wsStatusMap: {}, updateIntervalMinutes: 60 },
		);
		expect(csv).toContain("Read-only");
		expect(csv).not.toContain("Reporting");
	});
});

describe("read-only host indicator", () => {
	it("replaces the connection and reporting pills", () => {
		render(<HostStatusPills host={readOnly} wsStatus={{ connected: false }} />);
		expect(
			screen.getByRole("button", { name: "Read-only" }),
		).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: /Reporting status/ }),
		).toBeNull();
		expect(screen.queryByRole("button", { name: /WebSocket/ })).toBeNull();
	});

	it("shows no read-only pill for a working host", () => {
		render(<HostStatusPills host={working} />);
		expect(screen.queryByRole("button", { name: "Read-only" })).toBeNull();
	});

	it("shows a badge in the Hosts table status column", () => {
		render(
			<table>
				<tbody>
					<HostTableRow
						host={readOnly}
						columns={[{ id: "status" }, { id: "ws_status" }]}
						isSelected={false}
						wsStatus={{ connected: false }}
					/>
				</tbody>
			</table>,
		);
		expect(screen.getByText("Read-only")).toBeInTheDocument();
		expect(screen.queryByText("Stale")).toBeNull();
		expect(screen.queryByText("WS")).toBeNull();
	});
});

describe("ReadOnlyHostBanner", () => {
	it("renders nothing for a working host", () => {
		const { container } = renderWithSummary(
			<ReadOnlyHostBanner host={working} />,
			{ read_only_hosts: 0 },
		);
		expect(container).toBeEmptyDOMElement();
	});

	it("says the host is read-only and when it will be removed", () => {
		renderWithSummary(<ReadOnlyHostBanner host={readOnly} />, {
			read_only_hosts: 1,
			removal_enabled: true,
			removal_after_days: 30,
		});
		const banner = screen.getByRole("status");
		expect(banner).toHaveTextContent("This host is read-only");
		expect(banner).toHaveTextContent("It will be removed on");
		expect(banner).toHaveTextContent("returns to service");
	});

	it("gives no removal date while removal is off", () => {
		renderWithSummary(<ReadOnlyHostBanner host={readOnly} />, {
			read_only_hosts: 1,
			removal_enabled: false,
			removal_after_days: 30,
		});
		expect(screen.getByRole("status")).not.toHaveTextContent("will be removed");
	});

	it("counts the removal period from the host's own read-only time", () => {
		const date = hostRemovalDate(readOnly, {
			removal_enabled: true,
			removal_after_days: 30,
		});
		expect(date.toISOString()).toBe("2026-12-31T09:00:00.000Z");
		expect(hostRemovalDate(readOnly, { removal_enabled: false })).toBeNull();
	});
});

describe("readOnlyHostsMessage", () => {
	const day = () => "31 Dec 2026";

	it("is empty when nothing is read-only", () => {
		expect(readOnlyHostsMessage({ read_only_hosts: 0 }, day)).toBe("");
		expect(readOnlyHostsMessage(undefined, day)).toBe("");
	});

	it("gives the count, the limit and the removal date", () => {
		const text = readOnlyHostsMessage(
			{
				read_only_hosts: 40,
				max_hosts: 10,
				removal_enabled: true,
				removal_at: "2026-12-31T09:00:00Z",
			},
			day,
		);
		expect(text).toContain("40 hosts are read-only");
		expect(text).toContain("your plan allows 10 hosts");
		expect(text).toContain("The first will be removed on 31 Dec 2026.");
		expect(text).toContain("Upgrade your plan");
		expect(text).not.toContain("—");
	});

	it("leaves the removal date out while removal is off", () => {
		const text = readOnlyHostsMessage(
			{ read_only_hosts: 1, max_hosts: 10, removal_enabled: false },
			day,
		);
		expect(text).toContain("1 host is read-only");
		expect(text).not.toContain("removed on");
	});
});
