import {
	ArrowDown,
	ArrowUp,
	ArrowUpDown,
	CheckSquare,
	Square,
} from "lucide-react";
import { useEffect, useRef } from "react";
import { useIsDesktop } from "../../hooks/useMediaQuery";
import { useWindowedRows } from "../../hooks/useWindowedRows";
import { spacerHeight } from "../../utils/windowing";
import MobileSelectAll from "../ui/MobileSelectAll";
import TableShell from "../ui/TableShell";
import ColumnFilterMenu from "./ColumnFilterMenu";
import {
	COLUMN_SORT_KEYS,
	COLUMN_TITLES,
	cellDivider,
	getColumnAlignment,
	getStickyColumns,
	HostMobileCard,
	HostTableRow,
	stickyCellProps,
} from "./HostRows";

export const DESKTOP_ROW_ESTIMATE = 53;
export const MOBILE_CARD_ESTIMATE = 260;
export const MOBILE_CARD_GAP = 12;

const SortIcon = ({ active, direction }) => {
	if (!active) return <ArrowUpDown className="h-4 w-4" />;
	return direction === "asc" ? (
		<ArrowUp className="h-4 w-4" />
	) : (
		<ArrowDown className="h-4 w-4" />
	);
};

const HostsGroupSection = ({
	groupName,
	groupHosts,
	showHeader,
	windowed,
	scrollerRef,
	columns,
	selectedHostsSet,
	wsStatusMap,
	tickNow,
	rowCtx,
	isFavourite = () => false,
	sortField,
	sortDirection,
	onSort,
	onSelectAll,
	selectAllLabel,
	onWindowIds,
	resetKey,
	filterFor,
	facetParams,
}) => {
	const isDesktop = useIsDesktop();
	const bodyRef = useRef(null);
	const gap = isDesktop ? 0 : MOBILE_CARD_GAP;
	const { start, end, rowHeight } = useWindowedRows({
		enabled: windowed,
		count: groupHosts.length,
		bodyRef,
		scrollerRef: isDesktop ? scrollerRef : null,
		gap,
		estimatedRowHeight: isDesktop ? DESKTOP_ROW_ESTIMATE : MOBILE_CARD_ESTIMATE,
		resetKey,
	});
	const visibleHosts = windowed ? groupHosts.slice(start, end) : groupHosts;
	const idsKey = visibleHosts.map((host) => host.api_id).join(",");

	useEffect(() => {
		if (!windowed || !onWindowIds) return undefined;
		onWindowIds(groupName, idsKey ? idsKey.split(",").filter(Boolean) : []);
		return () => onWindowIds(groupName, null);
	}, [windowed, onWindowIds, groupName, idsKey]);

	const topSpacer = spacerHeight(start, rowHeight, gap);
	const bottomSpacer = spacerHeight(groupHosts.length - end, rowHeight, gap);
	const allSelected = groupHosts.every((host) => selectedHostsSet.has(host.id));

	return (
		<div className="flex flex-col gap-3">
			{showHeader && (
				<div className="flex items-center justify-between bg-secondary-100 dark:bg-secondary-700 px-4 py-2 rounded-lg">
					<h3 className="text-sm font-medium text-secondary-900 dark:text-white">
						{groupName} ({groupHosts.length})
					</h3>
				</div>
			)}

			{!isDesktop &&
				groupHosts.length > 0 &&
				columns.some((column) => column.id === "select") && (
					<MobileSelectAll
						checked={allSelected}
						onToggle={() => onSelectAll(groupHosts)}
						label={
							!windowed && !showHeader ? "Select all on page" : selectAllLabel
						}
						checkedLabel="Deselect all"
					/>
				)}
			{!isDesktop ? (
				<div
					ref={bodyRef}
					className={
						windowed ? "flex flex-col gap-3" : "space-y-3 motion-stagger"
					}
					data-glass-table
				>
					{windowed && topSpacer > 0 && (
						<div
							data-window-spacer=""
							aria-hidden
							style={{ height: topSpacer }}
						/>
					)}
					{visibleHosts.map((host) => (
						<HostMobileCard
							key={host.id}
							host={host}
							columns={columns}
							isSelected={selectedHostsSet.has(host.id)}
							wsStatus={wsStatusMap[host.api_id]}
							hostGroups={rowCtx.hostGroups}
							hostDownThresholdSeconds={rowCtx.hostDownThresholdSeconds}
							updateIntervalMinutes={rowCtx.updateIntervalMinutes}
							tickNow={tickNow}
							onSelect={rowCtx.onSelect}
							onNavigate={rowCtx.onNavigate}
							onRebootHost={rowCtx.onRebootHost}
							statusText={rowCtx.statusText}
							isFavourite={isFavourite(host.id)}
							onToggleFavourite={rowCtx.onToggleFavourite}
							favouritesLoaded={rowCtx.favouritesLoaded}
							favouritesFull={rowCtx.favouritesFull}
						/>
					))}
					{windowed && bottomSpacer > 0 && (
						<div
							data-window-spacer=""
							aria-hidden
							style={{ height: bottomSpacer }}
						/>
					)}
				</div>
			) : (
				<TableShell
					flow
					className="border border-secondary-200/70 dark:border-white/10"
				>
					<table
						aria-rowcount={windowed ? groupHosts.length + 1 : undefined}
						className="w-full divide-y divide-secondary-200 dark:divide-secondary-600"
					>
						<thead className="bg-secondary-50 dark:bg-secondary-700">
							<tr aria-rowindex={windowed ? 1 : undefined}>
								{columns.map((column, columnIndex) => {
									const stickyCell = stickyCellProps(
										getStickyColumns(columns),
										column.id,
									);
									const sortKey = COLUMN_SORT_KEYS[column.id];
									const fullName = COLUMN_TITLES[column.id] ? (
										<span className="sr-only">{`, ${COLUMN_TITLES[column.id]}`}</span>
									) : null;
									const alignment = getColumnAlignment(column.id);
									const filter = filterFor?.(column.id);
									const content =
										column.id === "select" ? (
											<button
												type="button"
												aria-label={selectAllLabel}
												title={selectAllLabel}
												onClick={() => onSelectAll(groupHosts)}
												className="th-sort"
											>
												{allSelected ? (
													<CheckSquare className="h-4 w-4" />
												) : (
													<Square className="h-4 w-4" />
												)}
											</button>
										) : sortKey ? (
											<button
												type="button"
												onClick={() => onSort(sortKey)}
												className={
													column.id === "last_patch_status"
														? "th-sort w-20 whitespace-normal text-left"
														: "th-sort"
												}
											>
												{column.label}
												{fullName}
												<SortIcon
													active={sortField === sortKey}
													direction={sortDirection}
												/>
											</button>
										) : (
											<span>
												{column.label}
												{fullName}
											</span>
										);
									return (
										<th
											key={column.id}
											scope="col"
											title={COLUMN_TITLES[column.id]}
											aria-sort={
												sortKey && sortField === sortKey
													? sortDirection === "asc"
														? "ascending"
														: "descending"
													: undefined
											}
											style={stickyCell.style}
											className={`px-3 sm:px-4 py-2 ${alignment.text} text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap ${cellDivider(columns, columnIndex)} ${stickyCell.className}`}
										>
											{filter ? (
												<span
													className={`inline-flex items-center gap-1 ${alignment.justify}`}
												>
													{content}
													<ColumnFilterMenu
														label={column.label}
														config={filter}
														facetParams={facetParams}
													/>
												</span>
											) : (
												content
											)}
										</th>
									);
								})}
							</tr>
						</thead>
						<tbody
							ref={bodyRef}
							className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600"
						>
							{windowed && topSpacer > 0 && (
								<tr
									data-window-spacer=""
									aria-hidden
									style={{ height: topSpacer }}
								>
									<td colSpan={columns.length} className="p-0 border-0" />
								</tr>
							)}
							{visibleHosts.map((host, index) => (
								<HostTableRow
									key={host.id}
									host={host}
									columns={columns}
									isSelected={selectedHostsSet.has(host.id)}
									wsStatus={wsStatusMap[host.api_id]}
									tickNow={tickNow}
									isFavourite={isFavourite(host.id)}
									rowIndex={windowed ? start + index + 2 : undefined}
									{...rowCtx}
								/>
							))}
							{windowed && bottomSpacer > 0 && (
								<tr
									data-window-spacer=""
									aria-hidden
									style={{ height: bottomSpacer, borderTopWidth: 0 }}
								>
									<td colSpan={columns.length} className="p-0 border-0" />
								</tr>
							)}
						</tbody>
					</table>
				</TableShell>
			)}
		</div>
	);
};

export default HostsGroupSection;
