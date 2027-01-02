import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import BulkActionBar from "../../components/BulkActionBar";
import { pickTileMode } from "../../components/compliance/widgets/StatTileGrid";

describe("BulkActionBar", () => {
	it("renders nothing when closed", () => {
		render(
			<BulkActionBar open={false} summary="0 selected" onClear={() => {}} />,
		);
		expect(screen.queryByRole("region")).toBeNull();
	});

	it("shows the summary and actions, and clears on Escape", () => {
		const onClear = vi.fn();
		render(
			<BulkActionBar
				open
				summary="2 hosts selected"
				onClear={onClear}
				label="Bulk host actions"
			>
				<button type="button">Delete</button>
			</BulkActionBar>,
		);
		expect(
			screen.getByRole("region", { name: "Bulk host actions" }),
		).toBeInTheDocument();
		expect(screen.getAllByText("2 hosts selected").length).toBeGreaterThan(0);
		expect(screen.getByRole("button", { name: "Delete" })).toBeInTheDocument();
		fireEvent.keyDown(document, { key: "Escape" });
		expect(onClear).toHaveBeenCalledTimes(1);
		fireEvent.click(screen.getByRole("button", { name: "Clear selection" }));
		expect(onClear).toHaveBeenCalledTimes(2);
	});

	it("centres over the page content so the sidebar never covers it", () => {
		render(
			<BulkActionBar open summary="4 hosts selected" onClear={() => {}}>
				<button type="button">Delete</button>
			</BulkActionBar>,
		);
		const bar = screen.getByRole("region");
		expect(bar.className).not.toContain("left-1/2");
		expect(bar.className).toContain(
			"lg:left-[calc(var(--app-sidebar-w,0px)+0.75rem)]",
		);
		expect(bar.className).toContain("sm:w-fit");
		expect(bar.className).toContain("sm:mx-auto");
	});

	it("keeps the live region mounted so the first selection is announced", () => {
		const { container, rerender } = render(
			<BulkActionBar
				open={false}
				summary="1 host selected"
				onClear={() => {}}
			/>,
		);
		const live = container.querySelector('[aria-live="polite"]');
		expect(live).toHaveTextContent("");
		rerender(
			<BulkActionBar open summary="1 host selected" onClear={() => {}} />,
		);
		expect(container.querySelector('[aria-live="polite"]')).toBe(live);
		expect(live).toHaveTextContent("1 host selected");
	});

	it("does not clear on Escape typed in a field", () => {
		const onClear = vi.fn();
		render(
			<>
				<input aria-label="Search" />
				<BulkActionBar open summary="1 host selected" onClear={onClear} />
			</>,
		);
		fireEvent.keyDown(screen.getByLabelText("Search"), { key: "Escape" });
		expect(onClear).not.toHaveBeenCalled();
	});

	it("leaves Escape to an open dialog", () => {
		const onClear = vi.fn();
		render(
			<>
				<div role="dialog">Confirm</div>
				<BulkActionBar open summary="1 host selected" onClear={onClear} />
			</>,
		);
		fireEvent.keyDown(document, { key: "Escape" });
		expect(onClear).not.toHaveBeenCalled();
	});
});

describe("tile label fitting", () => {
	it("puts the icon beside the label until the shortest labels no longer fit", () => {
		expect(
			pickTileMode({ width: 300, valueWidths: [20], shortLabelWidths: [80] }),
		).toBe("inline");
		expect(
			pickTileMode({ width: 140, valueWidths: [20], shortLabelWidths: [80] }),
		).toBe("stacked");
	});
});

describe("StatPill suffix", () => {
	it("drops the suffix before the label has to shrink", async () => {
		const { suffixFits } = await import("../../components/ui/StatPill");
		expect(
			suffixFits({ width: 216, shortLabel: 70, value: 40, suffix: 24 }),
		).toBe(true);
		expect(
			suffixFits({ width: 146, shortLabel: 70, value: 40, suffix: 24 }),
		).toBe(false);
	});
});
