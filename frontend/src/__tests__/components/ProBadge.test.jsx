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

	it("uses a short label on one line in the compact form", () => {
		const compactText = (entitlements) => {
			state.entitlements = { ui: {}, ...entitlements };
			const { container, unmount } = render(<ProBadge compact />);
			const badge = container.querySelector("[role=img]");
			const out = {
				text: badge.textContent,
				classes: badge.className.split(/\s+/),
				title: badge.title,
			};
			unmount();
			return out;
		};
		expect(compactText({ edition: "ce" }).text).toBe("CE");
		expect(compactText({ edition: "pro", plan: "community" }).text).toBe("CR");
		expect(compactText({ edition: "pro" }).text).toBe("PRO");
		const cloud = compactText({
			edition: "pro",
			cloud: true,
			label: "Cloud Pro",
		});
		expect(cloud.text).toBe("Cloud");
		expect(cloud.title).toBe("PatchMon Cloud Pro");
		const long = compactText({
			edition: "pro",
			cloud: true,
			label: "Enterprise Cloud Unlimited",
		});
		expect(long.text).toBe("ECU");
		for (const cls of [
			"truncate",
			"max-w-10",
			"uppercase",
			"text-[8px]",
			"px-1",
		]) {
			expect(cloud.classes).toContain(cls);
		}
		expect(cloud.classes).not.toContain("line-clamp-2");
	});

	it("shows Community Registered for the free licence without a label", () => {
		state.entitlements = { edition: "pro", plan: "community", ui: {} };
		const { container, unmount } = render(<ProBadge />);
		expect(container.textContent).toBe("Registered");
		const badge = screen.getByRole("img", {
			name: "PatchMon Community Registered",
		});
		expect(badge).toHaveAttribute("title", "PatchMon Community Registered");
		unmount();
		expect(render(<ProBadge compact />).container.textContent).toBe("CR");
	});

	it("caps the expanded badge so a long label cannot squeeze the logo", () => {
		state.entitlements = {
			edition: "pro",
			plan: "pro",
			label: "Enterprise Cloud Unlimited",
			ui: {},
		};
		render(<ProBadge />);
		const badge = screen.getByRole("img", {
			name: "PatchMon Enterprise Cloud Unlimited",
		});
		expect(badge.className.split(/\s+/)).toEqual(
			expect.arrayContaining(["max-w-[4.75rem]", "truncate"]),
		);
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

	it("uses the Community tone for the free plan and never Community Registered on Cloud", () => {
		state.entitlements = { edition: "pro", plan: "community", ui: {} };
		const { unmount } = render(<ProBadge />);
		const free = screen.getByRole("img", {
			name: "PatchMon Community Registered",
		});
		expect(free.className).toContain("bg-warning-100");
		expect(free.className).not.toContain("from-primary-600");
		unmount();
		state.entitlements = {
			edition: "pro",
			plan: "community",
			cloud: true,
			ui: {},
		};
		render(<ProBadge />);
		expect(
			screen.getByRole("img", { name: "PatchMon Cloud" }),
		).toBeInTheDocument();
		expect(screen.queryByText("Community Registered")).toBeNull();
	});
});
