import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { hostCountsQuery, notReportingCount } from "../../queries/pageQueries";
import LoadError from "../LoadError";
import { ChartCardHeader } from "../ui/CardLinkIcon";
import { statTone } from "../ui/StatPill";
import { formatHosts, topOsSlices } from "./osDistributionGroups";

const ROW =
	"flex items-center justify-between gap-3 min-h-[44px] sm:min-h-[32px] px-2 rounded-md text-sm text-secondary-900 dark:text-white";

const exactHref = (item, slice) => {
	const known = (text) => {
		const value = String(text ?? "")
			.trim()
			.toLowerCase();
		return value !== "" && value !== "unknown";
	};
	return known(item?.os_type) && known(item?.os_version) ? slice.href : null;
};

const osRows = (distribution) =>
	(Array.isArray(distribution) ? distribution : [])
		.flatMap((item) =>
			topOsSlices([item]).slices.map((slice) => ({
				...slice,
				href: exactHref(item, slice),
			})),
		)
		.sort((a, b) => b.count - a.count || a.label.localeCompare(b.label));

const OsRow = ({ row }) => {
	const content = (
		<>
			<span className="min-w-0 [overflow-wrap:anywhere]">{row.label}</span>
			<span className="flex-shrink-0 tabular-nums text-secondary-600 dark:text-secondary-300">
				{formatHosts(row.count)}
			</span>
		</>
	);
	return (
		<li>
			{row.href ? (
				<Link
					to={row.href}
					className={`${ROW} hover:bg-secondary-100 dark:hover:bg-secondary-700/60 transition-colors`}
				>
					{content}
				</Link>
			) : (
				<span className={ROW}>{content}</span>
			)}
		</li>
	);
};

const InventoryCard = ({ distribution }) => {
	const query = useQuery(hostCountsQuery);
	const counts = query.data;
	const notReporting = notReportingCount(counts);
	const rows = osRows(distribution);
	const states = [
		{ label: "Up", value: counts?.up, tone: null },
		{ label: "Stale", value: counts?.stale, tone: "warning" },
		{ label: "Down", value: counts?.down, tone: "danger" },
	];

	return (
		<div className="card p-4 sm:p-6 w-full h-full flex flex-col">
			<ChartCardHeader title="Inventory" />
			<LoadError query={query} what="the host counts" compact />
			<dl className="grid grid-cols-3 gap-2 flex-shrink-0">
				{states.map(({ label, value, tone }) => (
					<div key={label} className="flex flex-col-reverse min-w-0">
						<dt className="text-sm text-secondary-600 dark:text-secondary-300">
							{label}
						</dt>
						<dd
							className={`text-xl font-semibold tabular-nums ${statTone(tone !== null && value > 0, tone ?? undefined).valueClass}`}
						>
							{value == null ? "-" : value.toLocaleString("en-GB")}
						</dd>
					</div>
				))}
			</dl>
			{notReporting > 0 && (
				<Link
					to="/hosts?filter=inactive"
					className="mt-1 inline-flex self-start items-center min-h-[44px] sm:min-h-0 text-sm font-medium text-primary-600 hover:underline dark:text-primary-400"
				>
					View {formatHosts(notReporting)} not reporting
				</Link>
			)}
			<h4 className="mt-3 mb-1 text-sm font-medium text-secondary-600 dark:text-secondary-300 flex-shrink-0">
				Operating systems
			</h4>
			{rows.length === 0 ? (
				<p className="text-sm text-secondary-500 dark:text-secondary-400">
					No operating system data yet.
				</p>
			) : (
				<ul
					className="max-h-[22rem] sm:max-h-64 overflow-y-auto -mx-2 pr-1"
					aria-label="Operating systems"
				>
					{rows.map((row) => (
						<OsRow key={row.key} row={row} />
					))}
				</ul>
			)}
		</div>
	);
};

export default InventoryCard;
