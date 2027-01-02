import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../contexts/ToastContext";
import Hosts from "../../pages/Hosts";
import { DESKTOP_WIDTH, setViewport } from "../viewport";

vi.setConfig({ testTimeout: 15000 });

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));

vi.mock("../../ee/macos/useMacLicenceGate", () => ({
	useMacLicenceGate: () => ({
		locked: false,
		destination: null,
		redirect: vi.fn(),
	}),
}));
vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canViewHosts: () => true,
		canViewPackages: () => true,
		canManagePatching: () => true,
		canRebootHosts: () => true,
		canManageHosts: () => true,
	}),
}));

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		dashboardAPI: {
			getHosts: ok({
				items: [
					{
						id: "h1",
						api_id: "a1",
						hostname: "web-01",
						friendly_name: "web-01",
						os_type: "Ubuntu",
						os_version: "22.04",
						status: "active",
						host_group_memberships: [],
						updatesCount: 0,
						securityUpdatesCount: 0,
						last_update: new Date().toISOString(),
					},
				],
				total: 500,
				limit: 50,
				offset: 0,
			}),
			getHostFilterOptions: ok({
				osDistribution: [
					{ os_type: "Ubuntu", os_version: "22.04" },
					{ os_type: "Ubuntu", os_version: "24.04" },
				],
			}),
			getHostCounts: ok({ total: 500 }),
			getWsStatusSummary: ok({}),
		},
		hostGroupsAPI: {
			list: ok([
				{ id: "g1", name: "Web" },
				{ id: "g2", name: "DB" },
			]),
		},
		settingsAPI: { getPublic: ok({}), get: ok({}), update: ok({}) },
		userPreferencesAPI: { get: ok({}), update: ok({}) },
		alertsAPI: { getAlertConfigByType: ok({ data: {} }) },
		adminHostsAPI: {},
	};
});

const renderAt = (entry) => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<ToastProvider>
				<MemoryRouter initialEntries={[entry]}>
					<Hosts />
				</MemoryRouter>
			</ToastProvider>
		</QueryClientProvider>,
	);
};

const searchButton = () => screen.getByRole("button", { name: "Search hosts" });
const isOpen = () =>
	!searchInput().parentElement.className.includes("md:hidden");
const searchInput = () => screen.getByPlaceholderText(/search hosts, ip/i);

beforeEach(() => {
	setViewport(DESKTOP_WIDTH);
	localStorage.clear();
	vi.stubGlobal(
		"fetch",
		vi.fn(() =>
			Promise.resolve({ ok: true, json: () => Promise.resolve({ data: {} }) }),
		),
	);
});

afterEach(() => {
	vi.unstubAllGlobals();
});

describe("Hosts collapsible search", () => {
	const openSearch = async () => {
		renderAt("/hosts");
		await screen.findByText("Total Hosts");
		fireEvent.click(searchButton());
		return screen.getByRole("button", { name: /filters/i });
	};

	it("starts collapsed, expands and focuses on click, collapses on empty blur", async () => {
		renderAt("/hosts");
		await screen.findByText("Total Hosts");
		expect(isOpen()).toBe(false);

		fireEvent.click(searchButton());
		expect(isOpen()).toBe(true);
		expect(document.activeElement).toBe(searchInput());

		fireEvent.blur(searchInput());
		expect(isOpen()).toBe(false);
	});

	it("defers the blur collapse until pointerup so the click lands", async () => {
		const filters = await openSearch();
		fireEvent.pointerDown(filters);
		fireEvent.blur(searchInput());
		expect(isOpen()).toBe(true);

		fireEvent.pointerUp(filters);
		expect(isOpen()).toBe(false);
	});

	it("collapses on pointercancel", async () => {
		const filters = await openSearch();
		fireEvent.pointerDown(filters);
		fireEvent.blur(searchInput());
		fireEvent.pointerCancel(filters);
		expect(isOpen()).toBe(false);
	});

	it("cancels the deferred collapse when the input is refocused", async () => {
		const filters = await openSearch();
		fireEvent.pointerDown(filters);
		fireEvent.blur(searchInput());
		fireEvent.focus(searchInput());
		fireEvent.pointerUp(filters);
		expect(isOpen()).toBe(true);
	});

	it("collapses immediately on Tab-away after a swallowed pointerup", async () => {
		const filters = await openSearch();
		fireEvent.pointerDown(filters);
		fireEvent.contextMenu(filters);
		fireEvent.blur(searchInput());
		expect(isOpen()).toBe(false);
	});

	it("stays open while it holds text, collapses when cleared externally", async () => {
		await openSearch();
		fireEvent.change(searchInput(), { target: { value: "web" } });
		fireEvent.blur(searchInput());
		expect(isOpen()).toBe(true);

		fireEvent.click(screen.getByText("Total Hosts"));
		await waitFor(() => expect(searchInput().value).toBe(""));
		expect(isOpen()).toBe(false);
	});

	it("stays open while editing after a refocus, even when the text is deleted", async () => {
		await openSearch();
		fireEvent.change(searchInput(), { target: { value: "web" } });
		fireEvent.blur(searchInput());
		fireEvent.focus(searchInput());
		fireEvent.change(searchInput(), { target: { value: "" } });
		expect(isOpen()).toBe(true);
	});

	it("Escape clears and collapses", async () => {
		await openSearch();
		fireEvent.change(searchInput(), { target: { value: "web" } });
		fireEvent.keyDown(searchInput(), { key: "Escape" });
		expect(searchInput().value).toBe("");
		expect(isOpen()).toBe(false);
	});

	it("starts expanded when the URL carries a search term", async () => {
		renderAt("/hosts?search=web");
		await screen.findByText("Total Hosts");
		expect(isOpen()).toBe(true);
		expect(searchInput().value).toBe("web");
	});
});
