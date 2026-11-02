import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));

const perms = { hosts: true, packages: true };
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canViewHosts: () => perms.hosts,
		canViewPackages: () => perms.packages,
	}),
}));

const { default: InventoryTabs } = await import(
	"../../components/layout/InventoryTabs"
);
const { getSectionKey } = await import("../../components/PageTransition");

const Where = () => {
	const loc = useLocation();
	return <div data-testid="where">{loc.pathname + loc.search}</div>;
};

const renderTabs = (active = "hosts", entry = "/hosts?status=up") =>
	render(
		<MemoryRouter initialEntries={[entry]}>
			<InventoryTabs active={active} />
			<Routes>
				<Route path="*" element={<Where />} />
			</Routes>
		</MemoryRouter>,
	);

beforeEach(() => {
	perms.hosts = true;
	perms.packages = true;
});

describe("InventoryTabs", () => {
	it("renders Hosts, Repos, Packages in order inside a labelled nav", () => {
		renderTabs();
		expect(
			screen.getByRole("navigation", { name: "Inventory sections" }),
		).toBeInTheDocument();
		const labels = screen.getAllByRole("button").map((b) => b.textContent);
		expect(labels).toEqual(["Hosts", "Repos", "Packages"]);
	});

	it("marks only the active tab with aria-current", () => {
		renderTabs("repositories");
		expect(screen.getByRole("button", { name: "Repos" })).toHaveAttribute(
			"aria-current",
			"page",
		);
		expect(screen.getByRole("button", { name: "Hosts" })).not.toHaveAttribute(
			"aria-current",
		);
	});

	it("navigates to the base path without query params", () => {
		renderTabs("hosts", "/hosts?status=up");
		fireEvent.click(screen.getByRole("button", { name: "Packages" }));
		expect(screen.getByTestId("where")).toHaveTextContent(/^\/packages$/);
		fireEvent.click(screen.getByRole("button", { name: "Repos" }));
		expect(screen.getByTestId("where")).toHaveTextContent(/^\/repositories$/);
	});

	it("omits Packages without can_view_packages", () => {
		perms.packages = false;
		renderTabs();
		expect(screen.getAllByRole("button").map((b) => b.textContent)).toEqual([
			"Hosts",
			"Repos",
		]);
	});

	it("omits Hosts and Repos without can_view_hosts and hides when only one tab remains", () => {
		perms.hosts = false;
		const { container } = renderTabs("packages", "/packages");
		expect(container.querySelector("nav")).toBeNull();
	});

	it("renders nothing when no tabs are permitted", () => {
		perms.hosts = false;
		perms.packages = false;
		const { container } = renderTabs();
		expect(container.querySelector("nav")).toBeNull();
	});
});

describe("PageTransition section key", () => {
	it("shares one key across the inventory sections", () => {
		const key = getSectionKey("/hosts");
		expect(getSectionKey("/packages")).toBe(key);
		expect(getSectionKey("/repositories")).toBe(key);
		expect(getSectionKey("/hosts/abc")).toBe(key);
	});

	it("keeps other sections distinct", () => {
		expect(getSectionKey("/")).toBe("home");
		expect(getSectionKey("/settings/users")).toBe("settings");
		expect(getSectionKey("/settings/branding")).toBe("settings");
		expect(getSectionKey("/reports")).not.toBe(getSectionKey("/hosts"));
	});
});
