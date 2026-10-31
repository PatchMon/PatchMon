import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import BulkActionBar from "../../components/BulkActionBar";
import { tilesFitTwoColumns } from "../../components/compliance/widgets/StatTileGrid";
import { pickStatLayout } from "../../components/ui/StatCardBody";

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
	it("switches the tile grid to one column when a label word cannot fit", () => {
		expect(
			tilesFitTwoColumns({ width: 300, labelWidths: [60], valueWidths: [10] }),
		).toBe(true);
		expect(
			tilesFitTwoColumns({ width: 182, labelWidths: [68], valueWidths: [10] }),
		).toBe(false);
	});

	it("stacks the icon, then shortens, then hides a stat label", () => {
		const measure = (t) => t.length * 7;
		expect(
			pickStatLayout({
				width: 120,
				labels: ["Repositories", "Repos"],
				measure,
			}),
		).toEqual({ stacked: false, label: "Repositories" });
		expect(
			pickStatLayout({ width: 90, labels: ["Repositories", "Repos"], measure }),
		).toEqual({ stacked: true, label: "Repositories" });
		expect(
			pickStatLayout({ width: 60, labels: ["Repositories", "Repos"], measure }),
		).toEqual({ stacked: true, label: "Repos" });
		expect(
			pickStatLayout({ width: 30, labels: ["Repositories", "Repos"], measure }),
		).toEqual({ stacked: true, label: null });
	});
});
