import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ProBadge from "../../components/ui/ProBadge";

const state = vi.hoisted(() => ({ entitlements: undefined }));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ entitlements: state.entitlements }),
}));

describe("ProBadge", () => {
	beforeEach(() => {
		state.entitlements = undefined;
	});

	it("shows PRO for the pro edition", () => {
		state.entitlements = { edition: "pro", ui: {} };
		const { container } = render(<ProBadge />);
		expect(container.textContent).toBe("PRO");
		const badge = screen.getByRole("img", { name: "PatchMon PRO" });
		expect(badge).toHaveAttribute("title", "PatchMon PRO");
		expect(badge.className).toContain("from-primary-600");
	});

	it("shows an orange CE badge for the community edition", () => {
		state.entitlements = { edition: "ce", ui: {} };
		const { container } = render(<ProBadge />);
		expect(container.textContent).toBe("CE");
		const badge = screen.getByRole("img", {
			name: "PatchMon Community Edition",
		});
		expect(badge).toHaveAttribute("title", "PatchMon Community Edition");
		expect(badge.className).toContain("bg-warning-100");
		expect(badge.className).toContain("dark:bg-warning-900");
	});

	it("renders nothing while entitlements are loading", () => {
		const { container } = render(<ProBadge />);
		expect(container).toBeEmptyDOMElement();
	});
});
