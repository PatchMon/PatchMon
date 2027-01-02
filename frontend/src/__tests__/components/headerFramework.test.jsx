import { act, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));

const withTotals = vi.fn();
vi.mock("../../utils/api", () => ({
	searchAPI: { withTotals: (...args) => withTotals(...args) },
}));

const { PageHeaderContext } = await import("../../contexts/PageHeaderContext");
const {
	default: PageHeader,
	HeaderActionButton,
	HeaderTabs,
	HeaderIconButton,
} = await import("../../components/layout/PageHeader");
const { default: SearchModal } = await import(
	"../../components/search/SearchModal"
);

afterEach(() => {
	vi.useRealTimers();
	withTotals.mockReset();
});

const Slots = ({ children }) => {
	const [actionsEl, setActionsEl] = useState(null);
	const [toolbarEl, setToolbarEl] = useState(null);
	const [title, setTitle] = useState(null);
	return (
		<PageHeaderContext.Provider value={{ toolbarEl, actionsEl, setTitle }}>
			<header>
				<span data-testid="title">{title}</span>
				<div data-testid="toolbar-slot" ref={setToolbarEl} />
				<div data-testid="actions-slot" ref={setActionsEl} />
			</header>
			<main data-testid="page">{children}</main>
		</PageHeaderContext.Provider>
	);
};

const TabbedPage = () => {
	const [active, setActive] = useState("a");
	return (
		<PageHeader
			title="Example"
			tabs={
				<HeaderTabs
					tabs={[
						{ id: "a", label: "Alpha" },
						{ id: "b", label: "Beta", badge: 2 },
					]}
					active={active}
					onChange={setActive}
				/>
			}
			actions={
				<HeaderIconButton
					icon={() => <svg />}
					label="Refresh example data"
					onClick={() => {}}
				/>
			}
		/>
	);
};

describe("PageHeader", () => {
	it("puts tabs and actions in the top bar and sets the title", () => {
		render(
			<Slots>
				<TabbedPage />
			</Slots>,
		);
		expect(screen.getByTestId("toolbar-slot")).toContainElement(
			screen.getByRole("button", { name: "Alpha" }),
		);
		expect(screen.getByTestId("actions-slot")).toContainElement(
			screen.getByRole("button", { name: "Refresh example data" }),
		);
		expect(screen.getByTestId("page")).toBeEmptyDOMElement();
		expect(screen.getByTestId("title")).toHaveTextContent("Example");
	});

	it("portals the toolbar into its own slot", () => {
		render(
			<Slots>
				<PageHeader toolbar={<input aria-label="Filter rows" />} />
			</Slots>,
		);
		expect(screen.getByTestId("toolbar-slot")).toContainElement(
			screen.getByRole("textbox", { name: "Filter rows" }),
		);
	});

	it("adds the actions of a page and of its open tab to the same slot", () => {
		const add = vi.fn();
		const Page = ({ tab }) => (
			<>
				<TabbedPage />
				{tab === "b" && (
					<PageHeader
						actions={
							<HeaderActionButton
								icon={() => <svg />}
								label="New thing"
								onClick={add}
							/>
						}
					/>
				)}
			</>
		);
		const { rerender } = render(
			<Slots>
				<Page tab="b" />
			</Slots>,
		);
		const button = screen.getByRole("button", { name: "New thing" });
		expect(screen.getByTestId("actions-slot")).toContainElement(button);
		expect(screen.getByTestId("title")).toHaveTextContent("Example");
		fireEvent.click(button);
		expect(add).toHaveBeenCalledTimes(1);
		rerender(
			<Slots>
				<Page tab="a" />
			</Slots>,
		);
		expect(screen.queryByRole("button", { name: "New thing" })).toBeNull();
		expect(
			screen.getByRole("button", { name: "Refresh example data" }),
		).toBeInTheDocument();
	});

	it("switches tabs through onChange", () => {
		render(
			<Slots>
				<TabbedPage />
			</Slots>,
		);
		const beta = screen.getByRole("button", { name: /Beta/ });
		expect(beta).not.toHaveAttribute("aria-current");
		fireEvent.click(beta);
		expect(beta).toHaveAttribute("aria-current", "page");
	});

	it("renders inline when there is no Layout", () => {
		render(<TabbedPage />);
		expect(screen.getByRole("button", { name: "Alpha" })).toBeInTheDocument();
	});
});

const LocationProbe = () => (
	<span data-testid="loc">{useLocation().pathname + useLocation().search}</span>
);

describe("SearchModal", () => {
	const renderModal = (onClose = vi.fn()) => {
		render(
			<MemoryRouter initialEntries={["/"]}>
				<Routes>
					<Route
						path="*"
						element={
							<>
								<SearchModal isOpen onClose={onClose} />
								<LocationProbe />
							</>
						}
					/>
				</Routes>
			</MemoryRouter>,
		);
		return onClose;
	};

	it("groups results, shows totals and links See all to the filtered list", async () => {
		vi.useFakeTimers();
		withTotals.mockResolvedValue({
			data: {
				results: [
					{ id: "p1", name: "openssh", type: "package", description: "" },
					{ id: "p2", name: "libssh", type: "package", description: "" },
				],
				totals: { package: 42, host: 0 },
				limit: 10,
			},
		});
		const onClose = renderModal();
		fireEvent.change(screen.getByRole("combobox", { name: "Search" }), {
			target: { value: "ssh" },
		});
		await act(async () => {
			await vi.advanceTimersByTimeAsync(300);
		});
		expect(withTotals).toHaveBeenCalledWith(
			"ssh",
			expect.objectContaining({ limit: 10 }),
		);
		expect(screen.getByText("openssh")).toBeInTheDocument();
		expect(screen.getByText("2 of 42")).toBeInTheDocument();
		fireEvent.click(
			screen.getByRole("option", { name: /See all in Packages \(42\)/ }),
		);
		expect(screen.getByTestId("loc")).toHaveTextContent("/packages?search=ssh");
		expect(onClose).toHaveBeenCalled();
	});

	it("moves with the arrow keys and opens the selection with Enter", async () => {
		vi.useFakeTimers();
		withTotals.mockResolvedValue({
			data: {
				results: [
					{ id: "h1", name: "web-01", type: "host", description: "" },
					{ id: "h2", name: "web-02", type: "host", description: "" },
				],
				totals: { host: 2 },
			},
		});
		renderModal();
		const input = screen.getByRole("combobox", { name: "Search" });
		fireEvent.change(input, { target: { value: "web" } });
		await act(async () => {
			await vi.advanceTimersByTimeAsync(300);
		});
		fireEvent.keyDown(input, { key: "ArrowDown" });
		fireEvent.keyDown(input, { key: "Enter" });
		expect(screen.getByTestId("loc")).toHaveTextContent("/hosts/h2");
	});

	it("does not search below 2 characters and shows a hint", async () => {
		vi.useFakeTimers();
		renderModal();
		fireEvent.change(screen.getByRole("combobox", { name: "Search" }), {
			target: { value: "s" },
		});
		await act(async () => {
			await vi.advanceTimersByTimeAsync(400);
		});
		expect(withTotals).not.toHaveBeenCalled();
		expect(screen.getAllByText(/at least 2 characters/).length).toBeGreaterThan(
			0,
		);
	});

	it("shows an error instead of No results when the request fails", async () => {
		vi.useFakeTimers();
		withTotals.mockRejectedValue({ response: { status: 403 } });
		renderModal();
		fireEvent.change(screen.getByRole("combobox", { name: "Search" }), {
			target: { value: "ssh" },
		});
		await act(async () => {
			await vi.advanceTimersByTimeAsync(300);
		});
		expect(
			screen.getAllByText("You do not have permission to search.").length,
		).toBeGreaterThan(0);
		expect(screen.queryByText(/No results/)).toBeNull();
	});

	it("ignores Enter while results belong to an older query", async () => {
		vi.useFakeTimers();
		withTotals.mockResolvedValue({
			data: {
				results: [{ id: "h1", name: "web-01", type: "host", description: "" }],
				totals: { host: 1 },
			},
		});
		renderModal();
		const input = screen.getByRole("combobox", { name: "Search" });
		fireEvent.change(input, { target: { value: "web" } });
		await act(async () => {
			await vi.advanceTimersByTimeAsync(300);
		});
		fireEvent.change(input, { target: { value: "webx" } });
		fireEvent.keyDown(input, { key: "Enter" });
		expect(screen.getByTestId("loc")).toHaveTextContent(/^\/$/);
	});

	it("points aria-activedescendant at the selected option", async () => {
		vi.useFakeTimers();
		withTotals.mockResolvedValue({
			data: {
				results: [{ id: "h1", name: "web-01", type: "host", description: "" }],
				totals: { host: 1 },
			},
		});
		renderModal();
		const input = screen.getByRole("combobox", { name: "Search" });
		fireEvent.change(input, { target: { value: "web" } });
		await act(async () => {
			await vi.advanceTimersByTimeAsync(300);
		});
		const option = screen.getByRole("option", { name: /web-01/ });
		expect(input).toHaveAttribute("aria-activedescendant", option.id);
		expect(option).toHaveAttribute("aria-selected", "true");
	});

	it("closes on Escape", () => {
		const onClose = renderModal();
		fireEvent.keyDown(document, { key: "Escape" });
		expect(onClose).toHaveBeenCalled();
	});
});
