import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import InlineMultiGroupEdit from "../../components/InlineMultiGroupEdit";
import { fullPillsThatFit } from "../../utils/groupPills";
import { setViewport } from "../viewport";

const GROUPS = ["Databases", "London", "PCI", "Weekend", "Customer"].map(
	(name, i) => ({ id: `g${i}`, name, color: "#3b82f6" }),
);
const ALL = "Databases, London, PCI, Weekend, Customer";

const expectAllNames = async () => {
	const tooltip = within(await screen.findByRole("tooltip"));
	for (const { name } of GROUPS)
		expect(tooltip.getByText(name)).toBeInTheDocument();
};

const show = (props) =>
	render(
		<InlineMultiGroupEdit
			oneLine
			value={GROUPS.map((g) => g.id)}
			options={GROUPS}
			onSave={vi.fn()}
			{...props}
		/>,
	);

afterEach(() => vi.restoreAllMocks());

describe("fullPillsThatFit", () => {
	it.each([
		["all of them", [50, 50], 104, { shown: 2, cut: false }],
		["room for the count", [50, 50, 50], 140, { shown: 2, cut: true }],
		[
			"no room for a second and the count",
			[50, 50, 50],
			130,
			{ shown: 1, cut: true },
		],
		["a first one that is too long", [200, 50], 100, { shown: 1, cut: true }],
		["a single one that is too long", [200], 100, { shown: 1, cut: true }],
		["not laid out yet", [200, 50], 0, { shown: 2, cut: false }],
	])("%s", (_name, widths, width, want) => {
		expect(fullPillsThatFit(widths, width, 30)).toEqual(want);
		expect(fullPillsThatFit([50, 50, 50], 140, 40).shown).toBe(1);
	});
});

describe("host groups on one line", () => {
	beforeEach(() => setViewport(1024));

	it("shows them all when they fit", () => {
		show();
		for (const { name } of GROUPS)
			expect(screen.getByText(name)).toBeInTheDocument();
		expect(screen.queryByText(/^\+/)).toBeNull();
	});

	it("counts the rest, and names them all on focus and on a tap", async () => {
		vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(80);
		show();
		expect(screen.getByText("+3")).toBeInTheDocument();
		const button = screen.getByRole("button", { name: `Host groups: ${ALL}` });
		act(() => button.focus());
		await expectAllNames();
		act(() => button.blur());
		expect(screen.queryByRole("tooltip")).toBeNull();
		fireEvent.click(button);
		await expectAllNames();
	});

	it("can still be edited", async () => {
		vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(80);
		const onSave = vi.fn().mockResolvedValue();
		show({ onSave });
		fireEvent.click(screen.getByTitle("Edit groups"));
		fireEvent.click(await screen.findByRole("checkbox", { name: "PCI" }));
		await act(async () => fireEvent.click(screen.getByTitle("Save")));
		expect(onSave).toHaveBeenCalledWith(["g0", "g1", "g3", "g4"]);
	});

	it("offers no editing where it is not allowed", () => {
		show({ disabled: true });
		expect(screen.queryByTitle("Edit groups")).toBeNull();
	});
});

it("wraps every group in full below the wide layout", () => {
	setViewport(1023);
	vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(80);
	show();
	for (const { name } of GROUPS)
		expect(screen.getByText(name)).not.toHaveClass("truncate");
	expect(screen.getByText("Databases").parentElement).toHaveClass("flex-wrap");
	expect(screen.queryByText(/^\+/)).toBeNull();
	expect(screen.queryByRole("button", { name: /^Host groups/ })).toBeNull();
});

it("lists 30 groups in columns, inside the window", async () => {
	setViewport(1280);
	vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(80);
	vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(400);
	vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(700);
	vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue(
		new DOMRect(600, 330, 100, 20),
	);
	vi.stubGlobal("innerWidth", 1280);
	vi.stubGlobal("innerHeight", 720);
	const many = Array.from({ length: 30 }, (_, i) => ({
		id: `m${i}`,
		name: `Production servers for customer number ${i + 1}, London`,
		color: "#3b82f6",
	}));
	show({ value: many.map((g) => g.id), options: many });
	act(() => screen.getByRole("button", { name: /^Host groups/ }).focus());
	const tooltip = await screen.findByRole("tooltip");
	for (const { name } of many)
		expect(within(tooltip).getByText(name)).toBeInTheDocument();
	expect(tooltip).toBeVisible();
	const top = Number.parseFloat(tooltip.style.top);
	const left = Number.parseFloat(tooltip.style.left);
	expect(top).toBeGreaterThanOrEqual(8);
	expect(top + 400).toBeLessThanOrEqual(712);
	expect(left).toBeGreaterThanOrEqual(8);
	expect(left + 700).toBeLessThanOrEqual(1272);
	expect(tooltip.querySelector("[style*=column-count]").style.columnCount).toBe(
		"3",
	);
	vi.unstubAllGlobals();
});
