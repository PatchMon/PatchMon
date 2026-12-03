import { act, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import KeyboardShortcuts, {
	sectionShortcuts,
} from "../../components/KeyboardShortcuts";

const navigation = [
	{ name: "Dashboard", href: "/" },
	{
		section: "ASSETS",
		items: [
			{ name: "Inventory", href: "/hosts" },
			{ name: "Docker", href: "/docker" },
		],
	},
	{
		section: "OPERATIONS",
		items: [{ name: "Patching", href: "/patching" }],
	},
];

const Where = () => <p data-testid="path">{useLocation().pathname}</p>;

const Harness = ({ onRefresh, isRefreshing = false, popover = false }) => {
	const [open, setOpen] = useState(false);
	return (
		<>
			<input aria-label="Field" />
			<div contentEditable="true" data-testid="editor" />
			<div data-shortcuts="off">
				<button type="button">Terminal</button>
			</div>
			<button type="button">Elsewhere</button>
			{popover && (
				<div role="dialog" aria-label="Popover">
					<button type="button">In popover</button>
				</div>
			)}
			<div role="listbox" aria-label="Options">
				<div role="option" aria-selected="false" tabIndex={-1}>
					Option
				</div>
			</div>
			<div role="menu">
				<button type="button" role="menuitem">
					Menu item
				</button>
			</div>
			<KeyboardShortcuts
				navigation={navigation}
				onRefresh={onRefresh}
				isRefreshing={isRefreshing}
				canSearch
				searchShortcut="Ctrl+K"
				open={open}
				onOpenChange={setOpen}
			/>
			<Where />
		</>
	);
};

const setup = ({ isRefreshing = false, popover = false } = {}) => {
	const onRefresh = vi.fn();
	render(
		<MemoryRouter initialEntries={["/"]}>
			<Harness
				onRefresh={onRefresh}
				isRefreshing={isRefreshing}
				popover={popover}
			/>
		</MemoryRouter>,
	);
	return { onRefresh, path: () => screen.getByTestId("path").textContent };
};

describe("keyboard shortcuts", () => {
	it("numbers the sidebar sections in order, at most nine", () => {
		expect(sectionShortcuts(navigation).map((s) => [s.key, s.name])).toEqual([
			["1", "Dashboard"],
			["2", "Inventory"],
			["3", "Docker"],
			["4", "Patching"],
		]);
		const many = Array.from({ length: 12 }, (_, i) => ({
			name: `S${i}`,
			href: `/s${i}`,
		}));
		expect(sectionShortcuts(many)).toHaveLength(9);
	});

	it("switches section on a number key", () => {
		const { path } = setup();
		fireEvent.keyDown(screen.getByText("Elsewhere"), { key: "3" });
		expect(path()).toBe("/docker");
		fireEvent.keyDown(document.body, { key: "1" });
		expect(path()).toBe("/");
	});

	it("refreshes the page's data on r", () => {
		const { onRefresh } = setup();
		fireEvent.keyDown(document.body, { key: "r" });
		expect(onRefresh).toHaveBeenCalledTimes(1);
	});

	it("never fires while typing, in opted-out areas or with modifiers", () => {
		const { onRefresh, path } = setup();
		fireEvent.keyDown(screen.getByLabelText("Field"), { key: "2" });
		fireEvent.keyDown(screen.getByTestId("editor"), { key: "r" });
		fireEvent.keyDown(screen.getByText("Terminal"), { key: "2" });
		fireEvent.keyDown(document.body, { key: "2", ctrlKey: true });
		fireEvent.keyDown(document.body, { key: "2", metaKey: true });
		fireEvent.keyDown(document.body, { key: "r", altKey: true });
		fireEvent.keyDown(document.body, { key: "R", shiftKey: true });
		expect(path()).toBe("/");
		expect(onRefresh).not.toHaveBeenCalled();
	});

	it("ignores shortcuts while another modal is open", () => {
		const { onRefresh, path } = setup();
		const modal = document.createElement("div");
		modal.setAttribute("role", "dialog");
		modal.setAttribute("aria-modal", "true");
		document.body.appendChild(modal);
		fireEvent.keyDown(document.body, { key: "2" });
		fireEvent.keyDown(document.body, { key: "r" });
		fireEvent.keyDown(document.body, { key: "?" });
		modal.remove();
		expect(path()).toBe("/");
		expect(onRefresh).not.toHaveBeenCalled();
		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
	});

	it("opens a focus-trapped help list on ? that closes on Escape and click-away", () => {
		const { path } = setup();
		const opener = screen.getByText("Elsewhere");
		opener.focus();
		fireEvent.keyDown(opener, { key: "?", shiftKey: true });
		const dialog = screen.getByRole("dialog", { name: "Keyboard shortcuts" });
		expect(dialog).toHaveTextContent("Refresh the data on this page");
		expect(dialog).toHaveTextContent("Inventory");
		expect(dialog.contains(document.activeElement)).toBe(true);
		fireEvent.keyDown(document.activeElement, { key: "2" });
		expect(path()).toBe("/");
		fireEvent.keyDown(document.activeElement, { key: "Escape" });
		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
		expect(document.activeElement).toBe(opener);

		fireEvent.keyDown(document.body, { key: "?" });
		act(() => {
			screen.getByLabelText("Close keyboard shortcuts").click();
		});
		expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
	});

	it("ignores keys pressed inside listboxes and menus", () => {
		const { onRefresh, path } = setup();
		fireEvent.keyDown(screen.getByText("Option"), { key: "2" });
		fireEvent.keyDown(screen.getByText("Menu item"), { key: "r" });
		expect(path()).toBe("/");
		expect(onRefresh).not.toHaveBeenCalled();
	});

	it("ignores keys while a non-modal popover is open", () => {
		const { onRefresh, path } = setup({ popover: true });
		fireEvent.keyDown(screen.getByText("In popover"), { key: "2" });
		fireEvent.keyDown(document.body, { key: "3" });
		fireEvent.keyDown(document.body, { key: "r" });
		expect(path()).toBe("/");
		expect(onRefresh).not.toHaveBeenCalled();
	});

	it("does not repeat a held R and accepts Caps Lock R", () => {
		const { onRefresh } = setup();
		fireEvent.keyDown(document.body, { key: "r", repeat: true });
		expect(onRefresh).not.toHaveBeenCalled();
		fireEvent.keyDown(document.body, { key: "R" });
		expect(onRefresh).toHaveBeenCalledTimes(1);
	});

	it("does nothing on R while a refresh is already running", () => {
		const { onRefresh } = setup({ isRefreshing: true });
		fireEvent.keyDown(document.body, { key: "r" });
		expect(onRefresh).not.toHaveBeenCalled();
	});
});
