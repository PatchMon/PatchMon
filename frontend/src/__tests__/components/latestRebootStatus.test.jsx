import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	default: { get: vi.fn(), post: vi.fn() },
}));

import LatestRebootStatus from "../../components/reboot/LatestRebootStatus";
import api from "../../utils/api";
import {
	FAILED_REBOOT_NOTICE_MS,
	latestRebootNotice,
} from "../../utils/rebootApi";

const renderStatus = (reboots) => {
	api.get.mockResolvedValue({ data: { reboots } });
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={client}>
			<MemoryRouter>
				<LatestRebootStatus hostId="h1" />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

describe("LatestRebootStatus on the host page", () => {
	beforeEach(() => api.get.mockReset());

	it("shows a failed reboot with the agent's reason", async () => {
		renderStatus([
			{
				id: "r1",
				status: "failed",
				error_message: "no reboot command found on this host",
				completed_at: new Date().toISOString(),
			},
		]);
		const link = await screen.findByRole("link", { name: /Reboot failed/ });
		expect(link.getAttribute("aria-label")).toContain(
			"no reboot command found on this host",
		);
		expect(link.getAttribute("href")).toContain("tab=activity&type=reboot");
		expect(api.get).toHaveBeenCalledWith("/hosts/h1/reboots", {
			params: { limit: 1 },
		});
	});

	it("shows a reboot in progress", async () => {
		renderStatus([{ id: "r1", status: "rebooting" }]);
		expect(await screen.findByRole("link", { name: /Rebooting/ })).toBeTruthy();
	});

	it("shows nothing once the last reboot completed", async () => {
		renderStatus([{ id: "r1", status: "completed" }]);
		await vi.waitFor(() => expect(api.get).toHaveBeenCalled());
		expect(screen.queryByRole("link")).toBeNull();
	});
});

describe("latestRebootNotice", () => {
	const now = Date.parse("2026-12-02T12:00:00Z");

	it("reports refused and timed-out reboots as failures", () => {
		expect(
			latestRebootNotice({ status: "refused", error_message: "policy" }, now),
		).toMatchObject({
			kind: "failed",
			label: "Reboot refused",
			message: "The agent refused the last reboot: policy",
		});
		expect(latestRebootNotice({ status: "timed_out" }, now)).toMatchObject({
			kind: "failed",
			label: "Reboot timed out",
			message: "The last reboot timed out.",
		});
	});

	it("stops showing an old failure", () => {
		const old = new Date(now - FAILED_REBOOT_NOTICE_MS - 1000).toISOString();
		expect(
			latestRebootNotice({ status: "failed", completed_at: old }, now),
		).toBeNull();
	});

	it("says when a queued reboot is scheduled for later", () => {
		expect(
			latestRebootNotice(
				{ status: "queued", scheduled_at: "2026-12-03T09:00:00Z" },
				now,
			),
		).toMatchObject({ kind: "active", label: "Reboot scheduled" });
		expect(latestRebootNotice({ status: "queued" }, now)).toMatchObject({
			label: "Reboot queued",
		});
	});

	it("ignores cancelled and completed reboots", () => {
		expect(latestRebootNotice({ status: "cancelled" }, now)).toBeNull();
		expect(latestRebootNotice({ status: "completed" }, now)).toBeNull();
		expect(latestRebootNotice(undefined, now)).toBeNull();
	});
});
