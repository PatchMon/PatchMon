import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { HostMobileCard } from "../../components/hosts/HostRows";

const renderCard = (updatesCount, securityUpdatesCount) =>
	render(
		<MemoryRouter>
			<HostMobileCard
				host={{
					id: "h1",
					friendly_name: "web-01",
					status: "active",
					updatesCount,
					securityUpdatesCount,
				}}
				columns={[{ id: "updates" }, { id: "security_updates" }]}
				isSelected={false}
				hostGroups={[]}
				onSelect={vi.fn()}
				onNavigate={vi.fn()}
			/>
		</MemoryRouter>,
	);

describe("Host row update counts", () => {
	it("shows zero updates and zero security updates in the neutral colour", () => {
		renderCard(0, 0);
		for (const label of ["0 Updates", "0 Security"]) {
			const button = screen.getByRole("button", { name: label });
			expect(button).toHaveClass("text-secondary-900");
			expect(button.className).not.toMatch(/primary-600|danger-600/);
		}
	});

	it("counts one update in the singular", () => {
		renderCard(1, 1);
		expect(screen.getByRole("button", { name: "1 Update" })).toBeVisible();
		expect(screen.getByRole("button", { name: "1 Security" })).toBeVisible();
	});

	it("colours counts above zero", () => {
		renderCard(4, 2);
		expect(screen.getByRole("button", { name: "4 Updates" })).toHaveClass(
			"text-primary-600",
		);
		expect(screen.getByRole("button", { name: "2 Security" })).toHaveClass(
			"text-danger-600",
		);
	});
});
