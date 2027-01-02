import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import AgentActivityTable from "../../components/host/AgentActivityTable";

const row = (reboot, status = "rebooting") => ({
	kind: "reboot",
	id: "r1",
	type: "reboot",
	status,
	occurred_at: new Date().toISOString(),
	reboot: { source: "manual", delay_seconds: 0, ...reboot },
});

const renderTable = (item, onCancel = vi.fn()) => {
	render(
		<MemoryRouter>
			<AgentActivityTable items={[item]} onCancelReboot={onCancel} />
		</MemoryRouter>,
	);
	return onCancel;
};

describe("Agent Activity reboot rows", () => {
	it("offers Cancel again while a requested cancel is still cancellable", () => {
		const onCancel = renderTable(
			row({ cancellable: true, cancel_requested: true }),
		);
		expect(screen.getAllByText("Cancel requested").length).toBeGreaterThan(0);
		const buttons = screen.getAllByRole("button", {
			name: "Cancel this reboot again",
		});
		fireEvent.click(buttons[0]);
		expect(onCancel).toHaveBeenCalledTimes(1);
	});

	it("does not wait for a boot on a reboot that ended without one", () => {
		renderTable(
			row(
				{ cancellable: false, boot_time_before: "2026-11-01T10:00:00Z" },
				"cancelled",
			),
		);
		expect(screen.queryAllByText(/not back yet/)).toHaveLength(0);
		expect(screen.getAllByText(/Boot time:/).length).toBeGreaterThan(0);
	});

	it("still waits for a boot on a timed-out reboot", () => {
		renderTable(
			row(
				{ cancellable: false, boot_time_before: "2026-11-01T10:00:00Z" },
				"timed_out",
			),
		);
		expect(screen.getAllByText(/not back yet/).length).toBeGreaterThan(0);
	});

	it("still waits for a boot on a reboot in progress", () => {
		renderTable(
			row(
				{ cancellable: true, boot_time_before: "2026-11-01T10:00:00Z" },
				"rebooting",
			),
		);
		expect(screen.getAllByText(/not back yet/).length).toBeGreaterThan(0);
	});

	it("says that a long reason can be opened, and shows all of it", () => {
		const reason = `${"The host was removed from its group. ".repeat(4)}END`;
		renderTable({ ...row({}, "cancelled"), error_message: reason });
		const [open] = screen.getAllByRole("button", { name: /Show all$/ });
		expect(open).toHaveAttribute("aria-expanded", "false");
		expect(screen.queryByText(/END/)).toBeNull();
		fireEvent.click(open);
		expect(screen.getAllByText(reason).length).toBeGreaterThan(0);
		expect(
			screen.getAllByRole("button", { name: /Show less$/ })[0],
		).toHaveAttribute("aria-expanded", "true");
	});

	it("shows no cancel once the reboot can no longer be cancelled", () => {
		renderTable(row({ cancellable: false }, "completed"));
		expect(
			screen.queryByRole("button", { name: /Cancel this reboot/ }),
		).toBeNull();
	});
});
