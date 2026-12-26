import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("../../utils/api", async (importOriginal) => ({
	...(await importOriginal()),
	default: { get: vi.fn(), post: vi.fn() },
}));

import HostRebootCard from "../../components/host/HostRebootCard";
import api from "../../utils/api";
import {
	kernelMismatch,
	lastRebootSummary,
	rebootAction,
	rebootNeed,
} from "../../utils/hostRebootCard";

const NOW = Date.parse("2026-12-03T12:00:00Z");

describe("rebootNeed", () => {
	it("is unknown until the first report", () => {
		expect(rebootNeed({ status: "pending", needs_reboot: true })).toEqual({
			state: "unknown",
			reason: null,
		});
	});
	it("gives the agent's reason, or the kernel when that is all we know", () => {
		expect(
			rebootNeed({
				status: "active",
				needs_reboot: true,
				reboot_reason: "libc6 was upgraded",
			}),
		).toEqual({ state: "yes", reason: "libc6 was upgraded" });
		expect(
			rebootNeed({
				status: "active",
				needs_reboot: true,
				kernel_version: "6.1.0-17",
				installed_kernel_version: "6.1.0-18",
			}).reason,
		).toMatch(/newer kernel is installed/);
		expect(rebootNeed({ status: "active", needs_reboot: false })).toEqual({
			state: "no",
			reason: null,
		});
	});
});

describe("kernelMismatch", () => {
	it("only reports kernels that differ", () => {
		expect(
			kernelMismatch({ kernel_version: "a", installed_kernel_version: "a" }),
		).toBeNull();
		expect(kernelMismatch({ kernel_version: "a" })).toBeNull();
		expect(
			kernelMismatch({ kernel_version: "a", installed_kernel_version: "b" }),
		).toEqual({ running: "a", installed: "b" });
	});
});

describe("lastRebootSummary", () => {
	it("reports outcome, time and source", () => {
		expect(
			lastRebootSummary(
				{
					status: "failed",
					source: "patch_run",
					completed_at: "2026-12-03T10:00:00Z",
					error_message: " no reboot command ",
				},
				NOW,
			),
		).toMatchObject({
			label: "Failed",
			badge: "badge-danger",
			at: "2026-12-03T10:00:00Z",
			upcoming: false,
			source: "After patching",
			error: "no reboot command",
		});
	});
	it("shows a future queued reboot as scheduled", () => {
		expect(
			lastRebootSummary(
				{
					status: "queued",
					source: "manual",
					scheduled_at: "2026-12-04T02:00:00Z",
					created_at: "2026-12-03T09:00:00Z",
				},
				NOW,
			),
		).toMatchObject({
			label: "Scheduled",
			at: "2026-12-04T02:00:00Z",
			upcoming: true,
		});
	});
	it("shows a pending cancel", () => {
		expect(
			lastRebootSummary({ status: "sent", cancel_requested: true }, NOW).label,
		).toBe("Cancel requested");
	});

	it("names the patch run a queued reboot waits for", () => {
		const held = {
			patch_run_id: "run-1",
			status: "cancelled",
			started_at: "2026-12-03T10:00:00Z",
			until: "2026-12-03T16:00:00Z",
		};
		const last = lastRebootSummary(
			{ status: "queued", source: "manual", held_by: held },
			NOW,
		);
		expect(last.heldRunId).toBe("run-1");
		expect(last.held).toMatch(/was stopped and the agent has not reported/);
		expect(last.held).toMatch(/restart the host yourself/);
		expect(
			lastRebootSummary(
				{
					status: "queued",
					source: "manual",
					held_by: { patch_run_id: "run-1", status: "running", until: null },
				},
				NOW,
			).held,
		).toMatch(/waits for a patch run on this host to finish/);
		expect(
			lastRebootSummary({ status: "queued", source: "manual" }, NOW).held,
		).toBeNull();
	});
});

describe("rebootAction", () => {
	it("blocks a second reboot while one is queued or running", () => {
		for (const status of ["queued", "sent", "rebooting"]) {
			const a = rebootAction({ available: true }, true, { status });
			expect(a.enabled).toBe(false);
			expect(a.note).toMatch(/already queued or in progress/);
		}
		expect(
			rebootAction({ available: true }, true, { status: "failed" }).enabled,
		).toBe(true);
	});
	it("hides the action without the reboot permission", () => {
		expect(rebootAction({ available: true }, false).show).toBe(false);
	});
	it("explains why a reboot cannot be sent and only allows scheduling", () => {
		expect(
			rebootAction(
				{
					available: false,
					schedulable: false,
					message: "This host's policy.yaml does not allow reboots.",
					fix: "Set allow_reboot: true.",
				},
				true,
			),
		).toEqual({
			show: true,
			enabled: false,
			note: "This host's policy.yaml does not allow reboots. Set allow_reboot: true.",
		});
		expect(
			rebootAction({ available: false, schedulable: true }, true).enabled,
		).toBe(true);
	});
});

const renderCard = (props, reboots = []) => {
	api.get.mockResolvedValue({ data: { reboots } });
	const client = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	render(
		<QueryClientProvider client={client}>
			<MemoryRouter>
				<HostRebootCard
					hostId="h1"
					host={{ status: "active", needs_reboot: false }}
					rebootState={{ available: true }}
					canReboot
					onReboot={() => {}}
					{...props}
				/>
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

describe("HostRebootCard", () => {
	beforeEach(() => api.get.mockReset());

	it("opens the reboot flow for a user who may reboot", () => {
		const onReboot = vi.fn();
		renderCard({
			onReboot,
			host: {
				status: "active",
				needs_reboot: true,
				reboot_reason: "Kernel updated",
			},
		});
		expect(screen.getByText("Kernel updated")).toBeTruthy();
		fireEvent.click(screen.getByRole("button", { name: /Reboot this host/ }));
		expect(onReboot).toHaveBeenCalledTimes(1);
	});

	it("offers scheduling when the agent is offline", () => {
		renderCard({
			rebootState: {
				available: false,
				schedulable: true,
				message:
					"The agent is not connected, so the host cannot be rebooted now.",
			},
		});
		expect(
			screen.getByRole("button", { name: /Schedule a reboot/ }).disabled,
		).toBe(false);
	});

	it("has no reboot button without can_reboot_hosts", () => {
		renderCard({ canReboot: false });
		expect(screen.queryByRole("button")).toBeNull();
		expect(screen.getByRole("link", { name: /Reboot history/ })).toBeTruthy();
	});

	it("shows the last reboot request and its outcome", async () => {
		renderCard({}, [
			{
				id: "r1",
				status: "timed_out",
				source: "manual",
				created_at: new Date().toISOString(),
				error_message: "host did not come back",
			},
		]);
		expect(await screen.findByText("Timed out")).toBeTruthy();
		expect(screen.getByText("host did not come back")).toBeTruthy();
		expect(api.get).toHaveBeenCalledWith("/hosts/h1/reboots", {
			params: { limit: 1 },
		});
	});

	it("disables the button and says why when the host cannot be rebooted", () => {
		renderCard({
			rebootState: {
				available: false,
				schedulable: false,
				message: "Reboots are turned off on this server.",
				fix: "",
			},
		});
		expect(
			screen.getByRole("button", { name: /Reboot this host/ }).disabled,
		).toBe(true);
		expect(
			screen
				.getByRole("button", { name: /Reboot this host/ })
				.getAttribute("aria-describedby"),
		).toBeTruthy();
		expect(
			screen.getByText("Reboots are turned off on this server."),
		).toBeTruthy();
	});
});
