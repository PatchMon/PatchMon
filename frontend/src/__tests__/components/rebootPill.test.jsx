import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import HostStatusPills from "../../components/HostStatusPills";
import { HostMobileCard, HostTableRow } from "../../components/hosts/HostRows";

const host = {
	id: "h1",
	friendly_name: "alpha",
	needs_reboot: true,
	reboot_reason: "Kernel updated",
	last_update: new Date().toISOString(),
};

describe("clickable reboot pill", () => {
	it("opens the reboot dialog on host detail without bubbling", () => {
		const onRebootClick = vi.fn();
		const parent = vi.fn();
		render(
			<div onClick={parent}>
				<HostStatusPills host={host} onRebootClick={onRebootClick} />
			</div>,
		);
		fireEvent.click(
			screen.getByRole("button", { name: "Reboot pending: reboot alpha" }),
		);
		expect(onRebootClick).toHaveBeenCalledWith(host);
		expect(parent).not.toHaveBeenCalled();
	});

	it("stays a plain pill without a handler", () => {
		render(<HostStatusPills host={host} />);
		expect(
			screen.getByRole("button", { name: "Reboot pending" }),
		).toBeInTheDocument();
		expect(screen.queryByRole("button", { name: /reboot alpha/ })).toBeNull();
	});

	it("opens from the table's reboot column without selecting the row", () => {
		const onRebootHost = vi.fn();
		const onRowClick = vi.fn();
		render(
			<table>
				<tbody onClick={onRowClick}>
					<HostTableRow
						host={host}
						columns={[{ id: "needs_reboot" }]}
						isSelected={false}
						onRebootHost={onRebootHost}
					/>
				</tbody>
			</table>,
		);
		fireEvent.click(
			screen.getByRole("button", { name: "Reboot required: reboot alpha" }),
		);
		expect(onRebootHost).toHaveBeenCalledWith(host);
		expect(onRowClick).not.toHaveBeenCalled();
	});

	it("is not clickable in a row when policy.yaml blocks reboots", () => {
		const onRebootHost = vi.fn();
		render(
			<table>
				<tbody>
					<HostTableRow
						host={{ ...host, agent_permissions: { allow_reboot: false } }}
						columns={[{ id: "needs_reboot" }]}
						isSelected={false}
						onRebootHost={onRebootHost}
					/>
				</tbody>
			</table>,
		);
		fireEvent.click(screen.getByRole("button", { name: "Reboot required" }));
		expect(onRebootHost).not.toHaveBeenCalled();
	});

	it("opens from the mobile card's status pill", () => {
		const onRebootHost = vi.fn();
		render(
			<MemoryRouter>
				<HostMobileCard
					host={host}
					columns={[]}
					isSelected={false}
					onSelect={vi.fn()}
					onNavigate={vi.fn()}
					onRebootHost={onRebootHost}
				/>
			</MemoryRouter>,
		);
		fireEvent.click(
			screen.getByRole("button", { name: "Reboot pending: reboot alpha" }),
		);
		expect(onRebootHost).toHaveBeenCalledWith(host);
	});
});
