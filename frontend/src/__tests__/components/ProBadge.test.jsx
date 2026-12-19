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

	it("shows an orange Community badge for an unlicensed install", () => {
		state.entitlements = { edition: "ce", ui: {} };
		const { container } = render(<ProBadge />);
		expect(container.textContent).toBe("Community");
		const badge = screen.getByRole("img", {
			name: "PatchMon Community",
		});
		expect(badge).toHaveAttribute("title", "PatchMon Community");
		expect(badge.className).toContain("bg-warning-100");
		expect(badge.className).toContain("dark:bg-warning-900");
	});

	it("shows the licence label on a Cloud context", () => {
		state.entitlements = {
			edition: "pro",
			cloud: true,
			label: "Cloud Pro",
			ui: {},
		};
		const { container } = render(<ProBadge />);
		expect(container.textContent).toBe("Cloud Pro");
		expect(
			screen.getByRole("img", { name: "PatchMon Cloud Pro" }).className,
		).toContain("from-primary-600");
	});

	it("shows Cloud, not CE, on a Cloud context without a labelled licence", () => {
		state.entitlements = { edition: "ce", cloud: true, ui: {} };
		const { container } = render(<ProBadge />);
		expect(container.textContent).toBe("Cloud");
		expect(
			screen.getByRole("img", { name: "PatchMon Cloud" }),
		).toBeInTheDocument();
	});

	it("shows a labelled self-hosted licence by its label", () => {
		state.entitlements = {
			edition: "pro",
			cloud: false,
			label: "Enterprise",
			ui: {},
		};
		const { container } = render(<ProBadge />);
		expect(container.textContent).toBe("Enterprise");
	});

	it("renders nothing while entitlements are loading", () => {
		const { container } = render(<ProBadge />);
		expect(container).toBeEmptyDOMElement();
	});

	it("wraps a long label in the compact form used by the collapsed sidebar", () => {
		state.entitlements = {
			edition: "pro",
			cloud: true,
			label: "Cloud Pro",
			ui: {},
		};
		render(<ProBadge compact />);
		const badge = screen.getByRole("img", { name: "PatchMon Cloud Pro" });
		expect(badge.className).toContain("whitespace-normal");
		expect(badge.className).toContain("break-normal");
		expect(badge.className).not.toContain("break-words");
		expect(badge.className).toContain("line-clamp-2");
		expect(badge.className).toContain("max-w-10");
		expect(badge.className).not.toContain("rounded-full");
		expect(badge.className).toContain("from-primary-600");
	});

	it("keeps a long label to two clipped lines in the compact form", () => {
		state.entitlements = {
			edition: "pro",
			cloud: true,
			label: "Enterprise Cloud Unlimited",
			ui: {},
		};
		render(<ProBadge compact />);
		const badge = screen.getByRole("img", {
			name: "PatchMon Enterprise Cloud Unlimited",
		});
		expect(badge).toHaveAttribute(
			"title",
			"PatchMon Enterprise Cloud Unlimited",
		);
		const classes = badge.className.split(/\s+/);
		expect(classes).toContain("line-clamp-2");
		expect(classes).not.toContain("block");
		expect(classes).not.toContain("inline-flex");
		expect(classes).toContain("max-h-[22px]");
		expect(classes).toContain("overflow-hidden");
		expect(classes).toContain("max-w-10");
	});

	it("shows Community Registered for the free licence without a label", () => {
		state.entitlements = { edition: "pro", plan: "community", ui: {} };
		const { container } = render(<ProBadge />);
		expect(container.textContent).toBe("Community Registered");
		expect(
			screen.getByRole("img", { name: "PatchMon Community Registered" }),
		).toBeInTheDocument();
	});

	it("prefers the licence label on the free plan, and keeps paid labels", () => {
		state.entitlements = {
			edition: "pro",
			plan: "community",
			label: "Community Plus",
			ui: {},
		};
		const { container, unmount } = render(<ProBadge />);
		expect(container.textContent).toBe("Community Plus");
		unmount();
		state.entitlements = { edition: "pro", plan: "pro", label: "Pro", ui: {} };
		expect(render(<ProBadge />).container.textContent).toBe("Pro");
	});

	it("fits Community Registered on two lines in the compact form", () => {
		state.entitlements = { edition: "pro", plan: "community", ui: {} };
		render(<ProBadge compact />);
		const classes = screen
			.getByRole("img", { name: "PatchMon Community Registered" })
			.className.split(/\s+/);
		expect(classes).toContain("line-clamp-2");
		expect(classes).toContain("break-normal");
		expect(classes).not.toContain("uppercase");
		expect(classes).toContain("text-[8px]");
	});
});
