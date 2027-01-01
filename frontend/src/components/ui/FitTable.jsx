import {
	ArrowDown,
	ArrowUp,
	ArrowUpDown,
	CheckSquare,
	ChevronLeft,
	ChevronRight,
	Square,
} from "lucide-react";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useFitRows } from "../../hooks/useFitRows";
import ColumnFilterMenu from "../hosts/ColumnFilterMenu";
import InfoTooltip from "./InfoTooltip";
import LoadingBlock from "./LoadingBlock";
import MobileSelectAll from "./MobileSelectAll";
import TableShell from "./TableShell";

const ROW = 40;
const HEAD = 33;
const SELECT_WIDTH = 40;
const ACTION_WIDTH = 108;
const GROWING_WIDTH = 160;
export const SETTLE_MS = 250;
const CELL = "px-2.5 text-sm text-secondary-900 dark:text-white";

export const pageNumbers = (page, pages) => {
	if (pages <= 5) return Array.from({ length: pages }, (_, i) => i + 1);
	const middle = Math.min(Math.max(page, 3), pages - 2);
	const list = [1];
	if (middle > 3) list.push("before");
	for (let p = middle - 1; p <= middle + 1; p += 1) {
		if (p > 1 && p < pages) list.push(p);
	}
	if (middle < pages - 2) list.push("after");
	list.push(pages);
	return list;
};

const PAGE_BUTTON =
	"inline-flex items-center justify-center rounded-md min-h-[44px] min-w-[44px] sm:min-h-[28px] sm:min-w-[28px] px-1.5 text-sm tabular-nums transition-colors disabled:opacity-50 disabled:cursor-not-allowed";

export const TablePager = ({
	page,
	pageSize,
	total,
	moreThan,
	onPage,
	one,
	many,
}) => {
	const pages = Math.max(1, Math.ceil(total / pageSize));
	const noun = total === 1 && !moreThan ? one : many;
	const shown = `${total.toLocaleString("en-GB")}${moreThan ? "+" : ""}`;
	return (
		<div className="mt-1.5 flex min-h-[28px] flex-shrink-0 flex-wrap items-center justify-between gap-2">
			<p className="text-sm text-secondary-500 dark:text-white/70 tabular-nums">
				{pages === 1
					? `${shown} ${noun}`
					: `${((page - 1) * pageSize + 1).toLocaleString("en-GB")} to ${Math.min(total, page * pageSize).toLocaleString("en-GB")} of ${shown} ${noun}`}
				<InfoTooltip content={moreThan} label={moreThan} className="ml-1" />
			</p>
			{pages > 1 && (
				<nav aria-label="Pages" className="flex items-center gap-0.5">
					<button
						type="button"
						onClick={() => onPage(page - 1)}
						disabled={page <= 1}
						aria-label="Previous page"
						className={`${PAGE_BUTTON} text-secondary-600 dark:text-white hover:bg-secondary-100 dark:hover:bg-secondary-600`}
					>
						<ChevronLeft className="h-4 w-4" />
					</button>
					{pageNumbers(page, pages).map((p) =>
						typeof p === "string" ? (
							<span
								key={p}
								aria-hidden="true"
								className="px-1 text-sm text-secondary-500 dark:text-white/70"
							>
								...
							</span>
						) : (
							<button
								key={p}
								type="button"
								onClick={() => onPage(p)}
								aria-label={`Page ${p}`}
								aria-current={p === page ? "page" : undefined}
								className={`${PAGE_BUTTON} ${
									p === page
										? "bg-primary-100 text-primary-700 font-semibold dark:bg-primary-900/40 dark:text-primary-200"
										: "max-sm:hidden text-secondary-600 dark:text-white hover:bg-secondary-100 dark:hover:bg-secondary-600"
								}`}
							>
								{p.toLocaleString("en-GB")}
							</button>
						),
					)}
					<button
						type="button"
						onClick={() => onPage(page + 1)}
						disabled={page >= pages}
						aria-label="Next page"
						className={`${PAGE_BUTTON} text-secondary-600 dark:text-white hover:bg-secondary-100 dark:hover:bg-secondary-600`}
					>
						<ChevronRight className="h-4 w-4" />
					</button>
				</nav>
			)}
		</div>
	);
};

export const useTableRows = (areaRef, options) =>
	useFitRows(areaRef, {
		row: ROW,
		head: HEAD,
		rowSelector: "tbody > tr",
		headSelector: "thead",
		min: 3,
		...options,
	});

const widthOf = (columns) =>
	columns.reduce((n, c) => n + (c.width ?? c.min ?? GROWING_WIDTH), 0);

export const fitColumns = (columns, room) => {
	let kept = columns;
	const droppable = columns
		.filter((c) => c.drop)
		.sort((a, b) => a.drop - b.drop);
	while (room > 0 && widthOf(kept) > room && droppable.length > 0) {
		const gone = droppable.shift();
		kept = kept.filter((c) => c !== gone);
	}
	return kept;
};

const useAreaWidth = (areaRef) => {
	const [width, setWidth] = useState(0);
	useLayoutEffect(() => {
		const area = areaRef.current;
		if (!area) return undefined;
		const measure = () => setWidth(area.clientWidth);
		measure();
		if (typeof ResizeObserver === "undefined") return undefined;
		const observer = new ResizeObserver(measure);
		observer.observe(area);
		return () => observer.disconnect();
	}, [areaRef]);
	return width;
};

const SortIcon = ({ state }) => {
	const Icon = !state ? ArrowUpDown : state === "asc" ? ArrowUp : ArrowDown;
	return <Icon className="h-3.5 w-3.5 flex-shrink-0" aria-hidden="true" />;
};

const SelectButton = ({ checked, onToggle, label, className = "" }) => (
	<button
		type="button"
		onClick={onToggle}
		aria-label={label}
		aria-pressed={checked}
		className={`flex items-center justify-center rounded ${className}`}
	>
		{checked ? (
			<CheckSquare className="h-4 w-4 text-primary-600 dark:text-primary-400" />
		) : (
			<Square className="h-4 w-4 text-secondary-400" />
		)}
	</button>
);

const HeaderCell = ({ column, sort, onSort }) => {
	const state = sort && sort.field === column.sort ? sort.order : null;
	const label = column.sort ? (
		<button
			type="button"
			onClick={() => onSort(column.sort)}
			className="th-sort min-w-0"
		>
			<span className="truncate">{column.label}</span>
			<SortIcon state={state} />
		</button>
	) : (
		<span className="truncate">{column.label}</span>
	);
	return (
		<th
			scope="col"
			title={column.title}
			aria-sort={
				state ? (state === "asc" ? "ascending" : "descending") : undefined
			}
			className="px-2.5 py-1 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap"
		>
			{column.filter ? (
				<span className="flex min-w-0 items-center gap-0.5">
					{label}
					<ColumnFilterMenu label={column.label} config={column.filter} />
				</span>
			) : (
				label
			)}
		</th>
	);
};

const FitTable = ({
	areaRef,
	pageSize,
	label,
	columns: wanted,
	dropsColumns = false,
	rows,
	rowKey = (r) => r.id,
	rowLabel,
	total,
	moreThan,
	page,
	onPage,
	one,
	many,
	sort,
	onSort,
	selection,
	rowAction,
	actionWidth = ACTION_WIDTH,
	onOpen,
	openKey,
	renderCard,
	busy,
	children,
}) => {
	const onPageRef = useRef(onPage);
	onPageRef.current = onPage;
	const hasRows = !children && total > 0;
	const [settledSize, setSettledSize] = useState(null);
	useEffect(() => {
		if (!hasRows || !pageSize || busy) return undefined;
		const timer = setTimeout(() => setSettledSize(pageSize), SETTLE_MS);
		return () => clearTimeout(timer);
	}, [hasRows, pageSize, busy]);

	const pages = pageSize ? Math.max(1, Math.ceil(total / pageSize)) : 1;
	const shownSize = useRef(null);
	useEffect(() => {
		if (!settledSize || settledSize !== pageSize || busy || !hasRows) return;
		const before = shownSize.current;
		shownSize.current = settledSize;
		const same =
			before && before !== settledSize
				? Math.floor(((page - 1) * before) / settledSize) + 1
				: page;
		const next = Math.min(same, pages);
		if (next !== page) onPageRef.current(next, true);
	}, [settledSize, pageSize, busy, hasRows, page, pages]);

	const body =
		children ??
		(rows.length === 0 && total > 0 ? <LoadingBlock className="h-40" /> : null);

	const selectable = selection
		? rows.filter((r) => selection.can(r)).map(rowKey)
		: [];
	const allSelected =
		selectable.length > 0 && selectable.every((k) => selection.keys.has(k));
	const sides = (selection ? SELECT_WIDTH : 0) + (rowAction ? actionWidth : 0);
	const width = useAreaWidth(areaRef);
	const columns = dropsColumns ? fitColumns(wanted, width - sides) : wanted;
	const minWidth = sides + widthOf(columns);

	const openFrom = (event, row) => {
		if (!onOpen || event.target.closest("button, a, input, select")) return;
		if (String(window.getSelection?.() ?? "")) return;
		onOpen(row);
	};

	return (
		<div className="flex min-h-0 flex-1 flex-col" aria-busy={busy || undefined}>
			<div ref={areaRef} className="min-h-0 flex-1 md:overflow-hidden">
				{body ?? (
					<>
						<TableShell className="hidden md:block h-full">
							<table
								aria-label={label}
								className="w-full table-fixed"
								style={{ minWidth }}
							>
								<colgroup>
									{selection && <col style={{ width: SELECT_WIDTH }} />}
									{columns.map((c) => (
										<col
											key={c.id}
											style={c.width ? { width: c.width } : undefined}
										/>
									))}
									{rowAction && <col style={{ width: actionWidth }} />}
								</colgroup>
								<thead className="bg-secondary-50 dark:bg-secondary-700">
									<tr>
										{selection && (
											<th scope="col" className="pl-2.5 text-left">
												<SelectButton
													checked={allSelected}
													onToggle={() =>
														selection.set(selectable, !allSelected)
													}
													label={
														allSelected
															? `Deselect these ${many}`
															: `Select these ${many}`
													}
													className="h-7 w-7 -ml-1.5"
												/>
											</th>
										)}
										{columns.map((c) => (
											<HeaderCell
												key={c.id}
												column={c}
												sort={sort}
												onSort={onSort}
											/>
										))}
										{rowAction && (
											<th scope="col" className="text-left">
												<span className="sr-only">Actions</span>
											</th>
										)}
									</tr>
								</thead>
								<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
									{rows.map((row) => {
										const key = rowKey(row);
										const selected = selection?.keys.has(key);
										return (
											<tr
												key={key}
												data-row-key={key}
												onClick={onOpen ? (e) => openFrom(e, row) : undefined}
												className={`h-10 ${selected || openKey === key ? "row-selected" : "row-hover"} ${onOpen ? "cursor-pointer" : ""}`}
											>
												{selection && (
													<td className="pl-2.5">
														{selection.can(row) && (
															<SelectButton
																checked={selected}
																onToggle={() => selection.set([key], !selected)}
																label={`Select ${rowLabel(row)}`}
																className="h-7 w-7 -ml-1.5"
															/>
														)}
													</td>
												)}
												{columns.map((c) => (
													<td
														key={c.id}
														className={`${CELL} h-10 ${c.className ?? ""}`}
													>
														<div className="flex items-center">
															<div
																className="min-w-0 truncate"
																title={c.text?.(row) || undefined}
															>
																{c.opens && onOpen ? (
																	<button
																		type="button"
																		onClick={() => onOpen(row)}
																		aria-haspopup="dialog"
																		className="max-w-full truncate align-middle text-left hover:underline rounded focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-primary-500"
																	>
																		{c.cell(row)}
																	</button>
																) : (
																	c.cell(row)
																)}
															</div>
															{c.after?.(row)}
														</div>
													</td>
												))}
												{rowAction && (
													<td className="h-10 pr-2.5 text-left whitespace-nowrap">
														{rowAction(row)}
													</td>
												)}
											</tr>
										);
									})}
								</tbody>
							</table>
						</TableShell>
						<div className="md:hidden flex flex-col gap-3">
							{selectable.length > 0 && (
								<MobileSelectAll
									checked={allSelected}
									onToggle={() => selection.set(selectable, !allSelected)}
									label={`Select these ${many}`}
									checkedLabel={`Deselect these ${many}`}
								/>
							)}
							<ul className="space-y-3" data-glass-table>
								{rows.map((row) => {
									const key = rowKey(row);
									const selected = selection?.keys.has(key);
									return (
										<li
											key={key}
											className={`card p-4 ${selected ? "ring-2 ring-primary-500" : ""}`}
										>
											{renderCard(row, {
												select: selection?.can(row) ? (
													<SelectButton
														checked={selected}
														onToggle={() => selection.set([key], !selected)}
														label={`Select ${rowLabel(row)}`}
														className="h-11 w-11 -ml-3 -my-2 flex-shrink-0"
													/>
												) : null,
												action: rowAction?.(row) ?? null,
											})}
										</li>
									);
								})}
							</ul>
						</div>
					</>
				)}
			</div>
			{!children && pageSize && total > 0 && (
				<TablePager
					page={Math.min(page, pages)}
					pageSize={pageSize}
					total={total}
					moreThan={moreThan}
					onPage={onPage}
					one={one}
					many={many}
				/>
			)}
		</div>
	);
};

export default FitTable;
