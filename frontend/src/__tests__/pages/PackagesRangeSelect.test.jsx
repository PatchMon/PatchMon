import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import Packages from "../../pages/Packages";
import { dashboardAPI, packagesAPI } from "../../utils/api";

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

vi.mock("../../components/PatchWizard", () => ({
	default: ({ isOpen, packageMeta }) =>
		isOpen ? (
			<div data-testid="wizard">{JSON.stringify(packageMeta || {})}</div>
		) : null,
}));

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		packagesAPI: {
			getAll: vi.fn(),
			getCategories: ok([]),
		},
		dashboardAPI: {
			getStats: ok({ cards: {} }),
			getHostOptions: ok([
				{ id: "h1", friendly_name: "win-01", os_type: "Windows Server 2022" },
			]),
			getHostDetail: ok({ stats: {} }),
		},
		settingsAPI: { getPublic: ok({}), get: ok({}) },
		userPreferencesAPI: { get: ok({}), update: ok({}) },
	};
});

const makePkg = (name, patchable = true) => ({
	id: `id-${name}`,
	name,
	category: "libs",
	stats: { totalInstalls: 1, updatesNeeded: patchable ? 1 : 0 },
	packageHosts: [
		{
			hostId: "h1",
			needsUpdate: patchable,
			patchSource: patchable ? "winget" : null,
		},
	],
});

const NAMES = ["pkg-a", "pkg-b", "pkg-c", "pkg-d", "pkg-e"];

const respond = (names, patchableMap = {}) => ({
	data: {
		packages: names.map((n) => makePkg(n, patchableMap[n] ?? true)),
		pagination: { total: names.length, pages: 1 },
		totalInstalls: names.length,
	},
});

const renderPage = (entry = "/packages") => {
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

const rowButtons = () =>
	[...document.querySelectorAll("tbody tr")].map((tr) =>
		tr.querySelector("td button"),
	);

const selectedCount = () =>
	[...document.querySelectorAll("tbody tr")].filter((tr) =>
		tr.classList.contains("row-selected"),
	).length;

const selectedFlags = () =>
	[...document.querySelectorAll("tbody tr")].map((tr) =>
		tr.classList.contains("row-selected"),
	);

const loaded = async (count = NAMES.length) => {
	await waitFor(() => expect(rowButtons()).toHaveLength(count));
};

beforeEach(() => {
	localStorage.clear();
	packagesAPI.getAll.mockImplementation(() => Promise.resolve(respond(NAMES)));
});

afterEach(() => {
	vi.clearAllMocks();
});

describe("a link that selects what Patch all leaves out", () => {
	it("selects only the updates of that kind that can be patched", async () => {
		const left = { "pkg-b": "driver", "pkg-c": "driver", "pkg-d": "optional" };
		packagesAPI.getAll.mockImplementation(() => {
			const res = respond(NAMES, { "pkg-c": false });
			for (const p of res.data.packages) {
				p.packageHosts[0].patchAllLeftOut = left[p.name];
			}
			return Promise.resolve(res);
		});
		renderPage("/packages?host=h1&filter=outdated&select=driver");
		await loaded();
		await waitFor(() =>
			expect(selectedFlags()).toEqual([false, true, false, false, false]),
		);
		expect(packagesAPI.getAll).toHaveBeenCalledWith(
			expect.objectContaining({ host: "h1", needsUpdate: "true", limit: 500 }),
		);
	});
});

describe("the Patch all hint for one host", () => {
	const show = (connected, security_updates) => {
		dashboardAPI.getHostDetail.mockResolvedValueOnce({
			data: {
				stats: { outdated_packages: 1, security_updates },
				patch_all: { updates: 0, apps: 0, left_out: { optional: 1 } },
				ws_status: { connected },
			},
		});
		renderPage("/packages?host=h1");
	};
	const button = () =>
		screen.findByRole("button", { name: "Patch all packages on this host" });

	it.each([
		[0, "This host is up to date with Patch all."],
		[
			1,
			"Patch all installs none of the waiting updates; 1 is a security update. Choose it with Patch selected.",
		],
	])("stands beside the button, %i security updates", async (n, text) => {
		show(true, n);
		expect(await screen.findByText(text)).toBeInTheDocument();
		expect(await button()).toBeEnabled();
		expect(await button()).toHaveAccessibleDescription(text);
		expect(
			screen.getByRole("link", { name: "Choose it with Patch selected." }),
		).toBeInTheDocument();
	});

	it("is not shown while the agent is offline", async () => {
		show(false, 0);
		await loaded();
		await waitFor(() => expect(dashboardAPI.getHostDetail).toHaveBeenCalled());
		expect(screen.queryByText(/up to date with Patch all/)).toBeNull();
	});
});

describe("Packages shift-click range selection", () => {
	it("selects the rows between the anchor and a shift-clicked row", async () => {
		renderPage("/packages?host=h1");
		await loaded();
		fireEvent.click(rowButtons()[1]);
		fireEvent.click(rowButtons()[3], { shiftKey: true });
		expect(selectedFlags()).toEqual([false, true, true, true, false]);
		expect(
			(await screen.findAllByText("3 packages selected")).length,
		).toBeGreaterThan(0);
	});

	it("selects a range in reverse direction", async () => {
		renderPage("/packages?host=h1");
		await loaded();
		fireEvent.click(rowButtons()[3]);
		fireEvent.click(rowButtons()[0], { shiftKey: true });
		expect(selectedFlags()).toEqual([true, true, true, true, false]);
	});

	it("deselects a range when the anchor action was a deselect", async () => {
		renderPage("/packages?host=h1");
		await loaded();
		fireEvent.click(rowButtons()[0]);
		fireEvent.click(rowButtons()[4], { shiftKey: true });
		expect(selectedCount()).toBe(5);
		fireEvent.click(rowButtons()[1]);
		fireEvent.click(rowButtons()[3], { shiftKey: true });
		expect(selectedFlags()).toEqual([true, false, false, false, true]);
	});

	it("keeps both the mobile cards and the table in step", async () => {
		renderPage("/packages?host=h1");
		await loaded();
		const cards = () => [...document.querySelectorAll(".md\\:hidden .card")];
		fireEvent.click(cards()[0].querySelector("button"));
		fireEvent.click(cards()[2].querySelector("button"), { shiftKey: true });
		expect(selectedFlags()).toEqual([true, true, true, false, false]);
	});

	it("skips rows that cannot be selected", async () => {
		packagesAPI.getAll.mockImplementation(() =>
			Promise.resolve(respond(NAMES, { "pkg-b": false, "pkg-c": false })),
		);
		renderPage("/packages?host=h1");
		await loaded();
		fireEvent.click(rowButtons()[0]);
		fireEvent.click(rowButtons()[3], { shiftKey: true });
		expect(selectedFlags()).toEqual([true, false, false, true, false]);
		expect(
			(await screen.findAllByText("2 packages selected")).length,
		).toBeGreaterThan(0);
	});

	it("treats shift-click with no anchor as a normal toggle", async () => {
		renderPage("/packages?host=h1");
		await loaded();
		fireEvent.click(rowButtons()[2], { shiftKey: true });
		expect(selectedFlags()).toEqual([false, false, true, false, false]);
	});

	it("resets the anchor when the sort changes the order", async () => {
		packagesAPI.getAll.mockImplementation((params) =>
			Promise.resolve(
				respond(params.order === "desc" ? [...NAMES].reverse() : NAMES),
			),
		);
		renderPage("/packages?host=h1");
		await loaded();
		fireEvent.click(rowButtons()[0]);
		fireEvent.click(screen.getAllByRole("button", { name: /^Status/ })[0]);
		await waitFor(() =>
			expect(
				document.querySelector("tbody tr td:nth-child(2)")?.textContent,
			).toContain("pkg-e"),
		);
		fireEvent.click(rowButtons()[3], { shiftKey: true });
		expect(selectedFlags()).toEqual([false, false, false, true, true]);
	});

	it("remembers meta for every package in the range", async () => {
		renderPage("/packages?host=h1");
		await loaded();
		await screen.findAllByText("win-01");
		fireEvent.click(rowButtons()[0]);
		fireEvent.click(rowButtons()[2], { shiftKey: true });
		fireEvent.click(
			await screen.findByRole("button", { name: /Patch selected/ }),
		);
		const wizard = await screen.findByTestId("wizard");
		const meta = JSON.parse(wizard.textContent);
		expect(Object.keys(meta).sort()).toEqual(["pkg-a", "pkg-b", "pkg-c"]);
		expect(meta["pkg-b"].source).toBe("winget");
	});
});

describe("Packages mobile select all", () => {
	it("selects and deselects every selectable package from the card list", async () => {
		packagesAPI.getAll.mockImplementation(() =>
			Promise.resolve(respond(NAMES, { "pkg-b": false })),
		);
		renderPage("/packages?host=h1");
		await loaded();
		const toggle = screen.getByRole("button", { name: "Select all on page" });
		expect(toggle.closest(".md\\:hidden")).not.toBeNull();
		fireEvent.click(toggle);
		expect(selectedFlags()).toEqual([true, false, true, true, true]);
		expect(toggle.textContent).toBe("Deselect all on page");
		fireEvent.click(toggle);
		expect(selectedCount()).toBe(0);
	});
});
