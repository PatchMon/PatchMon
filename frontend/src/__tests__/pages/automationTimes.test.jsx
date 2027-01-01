import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const get = vi.hoisted(() => vi.fn());
vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	return { ...actual, default: { ...actual.default, get } };
});
vi.mock("../../contexts/ToastContext", () => ({ useToast: () => ({}) }));

import Automation from "../../pages/Automation";
import { formatDate, setGlobalTimezone } from "../../utils/api";

const LAST = Date.parse("2027-01-01T07:10:00Z");
const NEXT = Date.parse("2027-01-02T02:00:00Z");
const job = (over) => ({
	name: "Agent Reports Cleanup",
	queue: "agent-reports-cleanup",
	description: "",
	schedule: "Daily at 2 AM UTC",
	lastRun: "1/1/2027, 7:10:00 AM UTC",
	lastRunTimestamp: LAST,
	nextRunTimestamp: NEXT,
	status: "Success",
	...over,
});

const show = async (automations) => {
	get.mockImplementation(async (url) => ({
		data: { data: url === "/automation/overview" ? { automations } : [] },
	}));
	render(
		<QueryClientProvider client={new QueryClient()}>
			<Automation />
		</QueryClientProvider>,
	);
	await screen.findAllByText(automations[0].name);
};

afterEach(() => setGlobalTimezone(null));

describe("the times on the Automation page", () => {
	it("are both in the organisation's zone, which is named", async () => {
		const away =
			new Intl.DateTimeFormat().resolvedOptions().timeZone === "Asia/Tokyo"
				? "America/New_York"
				: "Asia/Tokyo";
		setGlobalTimezone(away);
		await show([job()]);
		for (const at of [LAST, NEXT])
			expect(screen.getAllByText(formatDate(at, away)).length).toBe(2);
		expect(screen.getByText(/^Times are in .+ time\.$/)).toBeInTheDocument();
	});

	it("come from the server, and say so where there is none", async () => {
		await show([
			job({ nextRunTimestamp: 0 }),
			job({
				name: "Never",
				lastRun: "Never run yet",
				lastRunTimestamp: 0,
			}),
			job({ name: "Busy", status: "Running", lastRun: "Running now" }),
		]);
		expect(screen.getAllByText("Unknown")).toHaveLength(2);
		expect(screen.getAllByText("Never run yet")).toHaveLength(2);
		expect(screen.getAllByText("Running now")).toHaveLength(2);
		expect(screen.queryByText(/^Times are in/)).toBeNull();
	});
});
