import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import Packages from "../../pages/Packages";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({
		canViewHosts: () => true,
		canViewPackages: () => true,
		canManageHosts: () => true,
		canManagePatching: () => true,
		hasPermission: () => true,
	}),
}));

vi.mock("../../contexts/ToastContext", () => ({
	useToast: () => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }),
}));

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		packagesAPI: {
			getAll: ok({
				packages: [],
				pagination: { total: 0, pages: 1 },
				totalInstalls: 0,
			}),
			getCategories: ok(["editors", "libs"]),
		},
		dashboardAPI: {
			getStats: ok({ cards: {} }),
			getHostOptions: ok([{ id: "h1", friendly_name: "web-01" }]),
			getHostDetail: ok({ stats: {} }),
		},
		settingsAPI: { getPublic: ok({}), get: ok({}) },
		userPreferencesAPI: { get: ok({}), update: ok({}) },
	};
});

const renderAt = (entry) => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<MemoryRouter initialEntries={[entry]}>
				<Packages />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

beforeEach(() => {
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

describe("Packages header toolbar", () => {
	it("renders the search as a collapsible control", async () => {
		renderAt("/packages");
		const button = await screen.findByRole("button", {
			name: "Search packages",
		});
		fireEvent.click(button);
		expect(screen.getByPlaceholderText("Search packages...")).toBe(
			document.activeElement,
		);
	});

	it("opens and closes the filters panel", async () => {
		renderAt("/packages");
		const filters = await screen.findByRole("button", { name: "Filters" });
		expect(filters.getAttribute("aria-expanded")).toBe("false");
		expect(screen.queryByRole("dialog")).toBeNull();

		fireEvent.click(filters);
		expect(screen.getByRole("dialog").getAttribute("aria-label")).toBe(
			"Package filters",
		);
		expect(filters.getAttribute("aria-expanded")).toBe("true");

		fireEvent.keyDown(document, { key: "Escape" });
		await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
	});

	it("shows an active chip and clears it", async () => {
		renderAt("/packages?filter=security");
		const chip = await screen.findByRole("button", {
			name: /remove filter showing: security updates/i,
		});
		expect(
			screen.getByRole("button", { name: "Filters (1 active)" }),
		).toBeTruthy();
		fireEvent.click(chip);
		await waitFor(() =>
			expect(
				screen.queryByRole("button", { name: /remove filter/i }),
			).toBeNull(),
		);
	});
});
