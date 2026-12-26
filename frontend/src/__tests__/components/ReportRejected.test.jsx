import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import HostStatusPills from "../../components/HostStatusPills";
import ReportRejectedBanner from "../../components/host/ReportRejectedBanner";
import { HostTableRow } from "../../components/hosts/HostRows";
import { formatAlertType } from "../../utils/alertLabels";
import {
	hasRejectedReport,
	rejectedReportTooltip,
} from "../../utils/hostStatus";

const now = new Date().toISOString();
const healthy = {
	id: "h1",
	friendly_name: "big-host",
	status: "active",
	last_update: now,
};
const rejected = {
	...healthy,
	report_rejected_at: now,
	report_rejected_reason: "report_body_too_large",
	report_rejected_message:
		"Report exceeds the 5mb AGENT_UPDATE_BODY_LIMIT. Raise it in Settings then Environment.",
	last_full_report_at: new Date(Date.now() - 3 * 3600 * 1000).toISOString(),
};

describe("rejected report helpers", () => {
	it("flags only hosts with a refusal time", () => {
		expect(hasRejectedReport(healthy)).toBe(false);
		expect(hasRejectedReport(null)).toBe(false);
		expect(hasRejectedReport(rejected)).toBe(true);
	});

	it("explains the reason without blaming the agent's liveness", () => {
		const text = rejectedReportTooltip(rejected, () => "1 hour ago");
		expect(text).toContain("larger than the server accepts");
		expect(text).toContain("still checking in");
		expect(
			rejectedReportTooltip(
				{ ...rejected, report_rejected_reason: "report_too_many_packages" },
				() => "1 hour ago",
			),
		).toContain("more packages than one report can hold");
		expect(
			rejectedReportTooltip(
				{ ...rejected, report_rejected_reason: "report_too_many_entries" },
				() => "1 hour ago",
			),
		).toContain("one of its lists is longer than a report can hold");
		expect(
			rejectedReportTooltip(
				{ ...rejected, report_rejected_reason: "report_text_too_long" },
				() => "1 hour ago",
			),
		).toContain("one of its texts is longer than a report can hold");
		expect(rejectedReportTooltip(healthy, () => "x")).toBe("");
	});

	it("labels the alert event", () => {
		expect(formatAlertType("host_report_rejected")).toBe(
			"Host report rejected",
		);
	});
});

describe("ReportRejectedBanner", () => {
	it("renders nothing for a healthy host", () => {
		const { container } = render(<ReportRejectedBanner host={healthy} />);
		expect(container).toBeEmptyDOMElement();
	});

	it("says the package data is stale, why, and how to recover", () => {
		render(<ReportRejectedBanner host={rejected} />);
		const alert = screen.getByRole("alert");
		expect(alert).toHaveTextContent("Package data is out of date");
		expect(alert).toHaveTextContent("AGENT_UPDATE_BODY_LIMIT");
		expect(alert).toHaveTextContent("arrived 3 hours ago");
		expect(alert).toHaveTextContent("Fetch Report");
	});

	it.each([
		"report_too_many_packages",
		"report_too_many_entries",
		"report_text_too_long",
	])("does not suggest raising a limit for %s", (reason) => {
		render(
			<ReportRejectedBanner
				host={{
					...rejected,
					report_rejected_reason: reason,
					report_rejected_message:
						"Report holds more than 100000 entries in networkInterfaces, the most one report can hold.",
				}}
			/>,
		);
		const alert = screen.getByRole("alert");
		expect(alert).toHaveTextContent("100000 entries in networkInterfaces");
		expect(alert).toHaveTextContent("retries the report at longer intervals");
		expect(alert).not.toHaveTextContent("After raising the limit");
	});
});

describe("rejected report indicator", () => {
	it("adds a pill beside a fresh Reporting pill", () => {
		render(<HostStatusPills host={rejected} />);
		expect(
			screen.getByRole("button", { name: "Reporting status: Reporting" }),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Report rejected" }),
		).toBeInTheDocument();
	});

	it("shows no pill for a healthy host", () => {
		render(<HostStatusPills host={healthy} />);
		expect(
			screen.queryByRole("button", { name: "Report rejected" }),
		).toBeNull();
	});

	it("shows a badge in the Hosts table status column", () => {
		render(
			<table>
				<tbody>
					<HostTableRow
						host={rejected}
						columns={[{ id: "status" }]}
						isSelected={false}
					/>
				</tbody>
			</table>,
		);
		expect(screen.getByText("Reporting")).toBeInTheDocument();
		expect(screen.getByText("Report rejected")).toBeInTheDocument();
	});
});
