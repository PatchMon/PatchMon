import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Repositories from "../../pages/Repositories";
import { repositoryAPI } from "../../utils/api";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ canViewHosts: () => true, canViewPackages: () => true }),
}));

vi.mock("../../utils/api", async (importOriginal) => {
	const actual = await importOriginal();
	const ok = (data) => vi.fn(() => Promise.resolve({ data }));
	return {
		...actual,
		repositoryAPI: {
			list: ok({
				items: [
					{
						id: "r1",
						name: "main",
						url: "https://archive.ubuntu.com/ubuntu",
						repo_type: "deb",
						distribution: "stable",
						is_active: true,
						isSecure: true,
						hostCount: 2,
					},
				],
				total: 1,
				limit: 50,
				offset: 0,
			}),
			getStats: ok({
				totalRepositories: 10,
				activeRepositories: 8,
				secureRepositories: 7,
				securityPercentage: 70,
				staleRepositories: 3,
			}),
			delete: ok({}),
		},
		dashboardAPI: {
			getHostOptions: ok([{ id: "h1", friendly_name: "web-01" }]),
		},
	};
});

const LocationProbe = () => {
	const { search } = useLocation();
	return <div data-testid="loc">{search}</div>;
};

const renderAt = (entry) => {
	const queryClient = new QueryClient({
		defaultOptions: { queries: { retry: false } },
	});
	return render(
		<QueryClientProvider client={queryClient}>
			<MemoryRouter initialEntries={[entry]}>
				<Repositories />
				<LocationProbe />
			</MemoryRouter>
		</QueryClientProvider>,
	);
};

const lastListParams = () => repositoryAPI.list.mock.calls.at(-1)[0];

beforeEach(() => {
	localStorage.clear();
	repositoryAPI.list.mockClear();
});

describe("Repositories header toolbar", () => {
	it("puts search in the header toolbar and opens and closes the Filters panel", async () => {
		renderAt("/repositories");
		await screen.findByText("Stale Repositories");
		expect(
			screen.getByRole("button", { name: "Search repositories" }),
		).toBeTruthy();
		expect(screen.queryByRole("dialog")).toBeNull();

		const filters = screen.getByRole("button", { name: "Filters" });
		expect(filters.getAttribute("aria-haspopup")).toBe("dialog");
		fireEvent.click(filters);
		expect(
			screen.getByRole("dialog", { name: "Repository filters" }),
		).toBeTruthy();
		expect(filters.getAttribute("aria-expanded")).toBe("true");

		fireEvent.keyDown(document, { key: "Escape" });
		expect(screen.queryByRole("dialog")).toBeNull();
		expect(filters.getAttribute("aria-expanded")).toBe("false");
	});

	it("renders the stale count from staleRepositories", async () => {
		renderAt("/repositories");
		const card = (await screen.findByText("Stale Repositories")).closest(
			"button",
		);
		await waitFor(() => expect(card.textContent).toContain("3"));
	});

	it("sends stale: true when the Stale card is clicked, shows the chip, and Clear all removes it", async () => {
		renderAt("/repositories");
		const card = (await screen.findByText("Stale Repositories")).closest(
			"button",
		);
		expect(lastListParams().stale).toBeUndefined();

		fireEvent.click(card);
		await waitFor(() => expect(lastListParams().stale).toBe(true));
		expect(await screen.findByText("Stale (no hosts)")).toBeTruthy();

		fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
		await waitFor(() => expect(lastListParams().stale).toBeUndefined());
		expect(screen.queryByText("Stale (no hosts)")).toBeNull();
	});

	it("starts with the stale filter applied from ?stale=true", async () => {
		renderAt("/repositories?stale=true");
		expect(await screen.findByText("Stale (no hosts)")).toBeTruthy();
		await waitFor(() => expect(lastListParams().stale).toBe(true));
	});

	it("toggles stale from inside the Filters panel", async () => {
		renderAt("/repositories");
		await screen.findByText("Stale Repositories");
		fireEvent.click(screen.getByRole("button", { name: "Filters" }));
		fireEvent.click(screen.getByRole("switch"));
		await waitFor(() => expect(lastListParams().stale).toBe(true));
	});

	it("Clear all removes both host and stale from the URL and the request", async () => {
		renderAt("/repositories?host=h1&stale=true");
		await screen.findByText("Stale (no hosts)");
		fireEvent.click(screen.getByRole("button", { name: "Clear all" }));
		await waitFor(() => expect(lastListParams().stale).toBeUndefined());
		await waitFor(() => expect(screen.getByTestId("loc").textContent).toBe(""));
		expect(lastListParams().host).toBeUndefined();
	});

	it("removing only the stale chip keeps host", async () => {
		renderAt("/repositories?host=h1&stale=true");
		fireEvent.click(
			await screen.findByRole("button", {
				name: "Remove filter Stale (no hosts)",
			}),
		);
		await waitFor(() => expect(lastListParams().stale).toBeUndefined());
		expect(screen.getByTestId("loc").textContent).toBe("?host=h1");
		expect(lastListParams().host).toBe("h1");
	});

	it("shows an OS family icon instead of the Database icon and no server icon in the hosts cell", async () => {
		const { container } = renderAt("/repositories");
		const icons = await screen.findAllByTestId("repo-os-icon");
		const icon = icons.find((el) => el.closest("tr"));
		expect(icon.getAttribute("aria-label")).toBe("Ubuntu (deb)");
		const row = icon.closest("tr");
		expect(row.querySelector("svg.lucide-database")).toBeNull();
		const hostCell = row.querySelector('[data-testid="repo-host-count"]');
		expect(hostCell.textContent).toBe("2 hosts");
		expect(hostCell.parentElement.querySelector("svg")).toBeNull();
		expect(container.querySelector("tbody svg.lucide-server")).toBeNull();
	});
});
