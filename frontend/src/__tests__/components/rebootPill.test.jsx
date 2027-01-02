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

	it("stays clickable and greyed in a row when policy.yaml blocks reboots", () => {
		const onRebootHost = vi.fn();
		const blocked = {
			...host,
			reboot_available: false,
			reboot_unavailable_reason: "policy_forbids",
		};
		render(
			<table>
				<tbody>
					<HostTableRow
						host={blocked}
						columns={[{ id: "needs_reboot" }]}
						isSelected={false}
						onRebootHost={onRebootHost}
					/>
				</tbody>
			</table>,
		);
		const badge = screen.getByRole("button", {
			name: "Reboot required: reboot alpha",
		});
		expect(badge.className).toMatch(/bg-secondary-100/);
		fireEvent.click(badge);
		expect(onRebootHost).toHaveBeenCalledWith(blocked);
	});

	it("puts a reboot action in the row actions, greyed when unavailable", () => {
		const onRebootHost = vi.fn();
		const blocked = {
			...host,
			needs_reboot: false,
			reboot_available: false,
			reboot_unavailable_reason: "no_permission",
		};
		render(
			<MemoryRouter>
				<table>
					<tbody>
						<HostTableRow
							host={blocked}
							columns={[{ id: "actions" }]}
							isSelected={false}
							onRebootHost={onRebootHost}
						/>
					</tbody>
				</table>
			</MemoryRouter>,
		);
		const button = screen.getByRole("button", {
			name: /^Reboot alpha \(unavailable/,
		});
		expect(button.className).toMatch(/opacity-50/);
		fireEvent.click(button);
		expect(onRebootHost).toHaveBeenCalledWith(blocked);
	});

	it("greys the pill when the host cannot be rebooted but keeps it clickable", () => {
		const onRebootClick = vi.fn();
		render(
			<HostStatusPills
				host={host}
				onRebootClick={onRebootClick}
				rebootUnavailableNote="Reboots are turned off on this server."
			/>,
		);
		const pill = screen.getByRole("button", {
			name: "Reboot pending: reboot alpha (unavailable)",
		});
		expect(pill.className).toMatch(/bg-secondary-100/);
		fireEvent.click(pill);
		expect(onRebootClick).toHaveBeenCalledWith(host);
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
