import { act, render, screen } from "@testing-library/react";
import { useRef, useState } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import FitTable, { SETTLE_MS } from "../../components/ui/FitTable";

const columns = [{ id: "n", label: "Name", cell: (r) => r.id }];
const all = Array.from({ length: 120 }, (_, i) => ({ id: `row-${i + 1}` }));
let moves;
let control;

const Table = ({ start, size: first, total = all.length, busy }) => {
	const areaRef = useRef(null);
	const [size, setSize] = useState(first);
	const [page, setPage] = useState(start);
	control = { setSize, setPage };
	return (
		<FitTable
			areaRef={areaRef}
			pageSize={size}
			label="Rows"
			columns={columns}
			rows={all.slice((page - 1) * size, page * size)}
			total={total}
			page={page}
			onPage={(p) => {
				moves.push(p);
				setPage(p);
			}}
			one="row"
			many="rows"
			busy={busy}
			renderCard={(r) => r.id}
		/>
	);
};

const settle = () => act(() => vi.advanceTimersByTime(SETTLE_MS + 10));

beforeEach(() => {
	vi.useFakeTimers();
	moves = [];
});
afterEach(() => vi.useRealTimers());

it("keeps the page of the address while the size of the window is still being measured", () => {
	render(<Table start={9} size={14} />);
	act(() => control.setSize(12));
	act(() => control.setSize(13));
	act(() => control.setSize(12));
	settle();
	settle();
	expect(moves).toEqual([]);
	expect(screen.getByRole("button", { name: "Page 9" })).toHaveAttribute(
		"aria-current",
		"page",
	);
});

it("keeps the first row in view when the window changes later", () => {
	render(<Table start={4} size={10} />);
	settle();
	act(() => control.setSize(6));
	settle();
	expect(moves).toEqual([6]);
	expect(screen.getAllByText("row-31").length).toBeGreaterThan(0);
	settle();
	expect(moves).toEqual([6]);
});

it("keeps a page that was opened after the size changed", () => {
	render(<Table start={4} size={10} />);
	settle();
	act(() => control.setPage(2));
	settle();
	expect(moves).toEqual([]);
});

it("goes to the last page when the address names one that is not there", () => {
	render(<Table start={4000} size={10} />);
	expect(screen.queryByRole("table")).toBeNull();
	settle();
	expect(moves).toEqual([12]);
	expect(screen.getAllByText("row-120").length).toBeGreaterThan(0);
});

it("does not judge the page by the number of rows of the filter before", () => {
	render(<Table start={9} size={10} total={20} busy />);
	settle();
	expect(moves).toEqual([]);
});
