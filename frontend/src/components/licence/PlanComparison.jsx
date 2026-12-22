import {
	formatLicenceDate,
	isInactiveState,
	visibleLimits,
} from "../../utils/licenceDisplay";
import { supportAccess } from "../../utils/supportAccess";
import TableShell from "../ui/TableShell";

export const PLAN_COLUMNS = [
	{ key: "community", title: "Community" },
	{ key: "registered", title: "Community Registered" },
	{ key: "pro", title: "PRO" },
];

export const PLAN_ROWS = [
	{
		key: "patching",
		label: "Patching and automation",
		cells: {
			community: "Unlimited",
			registered: "Unlimited",
			pro: "Unlimited",
		},
	},
	{
		key: "cve",
		label: "CVE scanning",
		cells: {
			community: "Locked",
			registered: "Unlocked on 25 hosts, 1 scan a day",
			pro: "Packs of 10 hosts, unlimited scans",
		},
	},
	{
		key: "live",
		label: "CVE live updates",
		cells: { community: "No", registered: "No", pro: "Yes" },
	},
	{
		key: "lookups",
		label: "CVE lookups a month",
		cells: {
			community: "None",
			registered: "100,000",
			pro: "Per your licence",
		},
	},
	{
		key: "macos",
		label: "macOS agent",
		cells: {
			community: "Locked",
			registered: "Unlocked on the same 25 hosts",
			pro: "Within your packs",
		},
	},
	{
		key: "msp",
		label: "MSP mode",
		cells: {
			community: "Locked",
			registered: "Locked",
			pro: "With Priority Support",
		},
	},
	{
		key: "support",
		label: "Support",
		cells: {
			community: "Community",
			registered: "Community",
			pro: "Standard or Priority",
		},
	},
];

export const currentPlan = (status) => {
	if (status?.state === "invalid") return null;
	if (!status || status.state === "unlicensed" || !status.licence) {
		return "community";
	}
	return status.licence.plan === "community" ? "registered" : "pro";
};

const plural = (n, one, many) => (n === 1 ? one : many);

const scansText = (n) => `${n} ${plural(n, "scan", "scans")} per host a day`;

export const planUsage = (status) => {
	const limits = visibleLimits(status?.limits);
	const host = limits.find((l) => l.key === "pmvas");
	const scans = limits.find((l) => l.key === "pmvas_scans_day");
	const cve = [];
	if (Number.isInteger(host?.used)) {
		cve.push({
			text: Number.isInteger(host.limit)
				? `${host.used} of ${host.limit} hosts used`
				: `${host.used} hosts used`,
			over: Boolean(host.over),
		});
	}
	if (Number.isInteger(scans?.limit)) {
		cve.push({
			text:
				status?.licence?.plan === "community" && scans.limit === 1
					? "Free: one scan per host a day"
					: scansText(scans.limit),
			over: Boolean(scans.over),
		});
	}
	const notes = cve.length > 0 ? { cve } : {};
	const pool = lookupsPool(status);
	const plan = currentPlan(status);
	if (pool && plan && plan !== "community") {
		notes.lookups = lookupsNote(pool);
	}
	return notes;
};

const number = (n) => Number(n).toLocaleString("en-GB");

export const LOOKUPS_POOL = "pmvas_lookups_month";

const lookupsPool = (status) =>
	(status?.pools ?? []).find((p) => p?.key === LOOKUPS_POOL);

const moduleState = (status, key) =>
	status.modules?.find((m) => m.key === key)?.state;

const supportCell = (status) =>
	supportAccess(
		{ plan: status.licence?.plan, trial: status.trial },
		status.support_tier,
	).text ?? "Community support";

const NO_CVE = { cve: "Not included", live: "No", lookups: "None" };

const inactiveCells = (status) => ({
	...(moduleState(status, "pmvas") === "absent"
		? NO_CVE
		: {
				cve: "Read-only, no new scans",
				live: "Off",
				lookups: "No new lookups",
			}),
	macos:
		moduleState(status, "macos") === "absent"
			? "Not included"
			: "Read-only, no patching or new Macs",
	msp:
		moduleState(status, "msp") === "read_only" ? "Read-only" : "Not included",
	support: "Not active",
});

const cveCell = (plan, hosts, scans) => {
	if (plan === "registered") {
		return Number.isInteger(hosts) && Number.isInteger(scans)
			? `Unlocked on ${hosts} hosts, ${scans} ${plural(scans, "scan", "scans")} a day`
			: undefined;
	}
	const covered = Number.isInteger(hosts)
		? `${hosts} hosts including Macs`
		: "Unlimited hosts";
	return `${covered}, ${Number.isInteger(scans) ? scansText(scans) : "unlimited scans"}`;
};

const macosCell = (plan, hosts, macs) => {
	if (Number.isInteger(hosts)) {
		return plan === "registered"
			? `Unlocked on the same ${hosts} hosts`
			: `Counted in the same ${hosts} hosts`;
	}
	return Number.isInteger(macs)
		? `Up to ${macs} ${plural(macs, "Mac", "Macs")}`
		: "Unlimited Macs";
};

export const planCells = (status) => {
	const plan = currentPlan(status);
	if (!plan || plan === "community") return {};
	if (isInactiveState(status.state)) return inactiveCells(status);
	const limits = visibleLimits(status?.limits);
	const limit = (key) => limits.find((l) => l.key === key)?.limit;
	const absent = (key) => moduleState(status, key) === "absent";
	const cells = { support: supportCell(status) };
	const live = limits.find((l) => l.key === "pmvas_live" && l.flag);
	if (live) cells.live = (live.limit ?? 0) > 0 ? "On" : "Off";
	const pool = lookupsPool(status);
	if (pool) {
		if (pool.included != null) cells.lookups = number(pool.included);
		else if (pool.unlimited) cells.lookups = "No monthly limit";
	}
	cells.cve = cveCell(plan, limit("pmvas"), limit("pmvas_scans_day"));
	if (absent("pmvas")) Object.assign(cells, NO_CVE);
	if (absent("macos")) cells.macos = "Not included";
	else if (moduleState(status, "macos") === "active") {
		cells.macos = macosCell(plan, limit("pmvas"), limit("macos"));
	}
	if (absent("msp")) cells.msp = "Not included";
	else if (moduleState(status, "msp") === "active") cells.msp = "Included";
	return cells;
};

const lookupsNote = (pool) => {
	if (pool.used == null)
		return [{ text: "No usage reported yet", over: false }];
	const text =
		pool.included != null
			? `${number(pool.used)} of ${number(pool.included)} used`
			: `${number(pool.used)} used`;
	const reset = pool.reset_at
		? `, resets ${formatLicenceDate(pool.reset_at)}`
		: "";
	const overBy = pool.over_by ?? 0;
	const notes = [{ text: `${text}${reset}`, over: overBy > 0 }];
	if (overBy > 0) notes.push({ text: `Over by ${number(overBy)}`, over: true });
	return notes;
};

const columnTitle = (column, current) =>
	column.key === current ? `${column.title} (you)` : column.title;

const CURRENT_CELL = "bg-primary-50 dark:bg-primary-900/20";

const Action = ({ column, current, actions }) => {
	const action = actions?.[column.key];
	if (action?.href) {
		return (
			<a
				href={action.href}
				target="_blank"
				rel="noopener noreferrer"
				onClick={action.onClick}
				className={`${action.primary ? "btn-primary" : "btn-outline"} min-h-[44px] w-full inline-flex items-center justify-center`}
			>
				{action.label}
			</a>
		);
	}
	if (action) {
		return (
			<button
				type="button"
				onClick={action.onClick}
				disabled={action.disabled}
				className={`${action.primary ? "btn-primary" : "btn-outline"} min-h-[44px] w-full disabled:opacity-50 disabled:cursor-not-allowed`}
			>
				{action.label}
			</button>
		);
	}
	if (column.key === current) {
		return (
			<span className="text-sm font-medium text-primary-700 dark:text-primary-300">
				Current
			</span>
		);
	}
	return null;
};

const CellText = ({ text, notes }) => (
	<>
		<span>{text}</span>
		{(notes ?? []).map((note) => (
			<span
				key={note.text}
				className={`block text-xs ${
					note.over
						? "font-medium text-danger-600 dark:text-danger-400"
						: "text-secondary-500 dark:text-secondary-400"
				}`}
			>
				{note.text}
			</span>
		))}
	</>
);

const PlanComparison = ({
	current = "community",
	notes = {},
	currentCells = {},
	actions = {},
	columns = PLAN_COLUMNS,
	rows = PLAN_ROWS,
	title = "Compare plans",
	compact = false,
}) => (
	<div className="card p-4 sm:p-6 flex flex-col gap-4">
		<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
			{title}
		</h2>
		{!compact && (
			<TableShell className="hidden md:block" unbounded>
				<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
					<thead className="bg-secondary-50 dark:bg-secondary-700">
						<tr>
							<th className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap">
								<span className="sr-only">Feature</span>
							</th>
							{columns.map((column) => (
								<th
									key={column.key}
									aria-current={column.key === current ? "true" : undefined}
									className={`px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap ${
										column.key === current ? CURRENT_CELL : ""
									}`}
								>
									{columnTitle(column, current)}
								</th>
							))}
						</tr>
					</thead>
					<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
						{rows.map((row) => (
							<tr key={row.key}>
								<th
									scope="row"
									className="px-3 sm:px-4 py-2 text-left text-sm font-medium text-secondary-900 dark:text-white whitespace-nowrap"
								>
									{row.label}
								</th>
								{columns.map((column) => (
									<td
										key={column.key}
										className={`px-3 sm:px-4 py-2 text-sm text-secondary-700 dark:text-secondary-200 ${
											column.key === current ? CURRENT_CELL : ""
										}`}
									>
										<CellText
											text={
												(column.key === current && currentCells[row.key]) ||
												row.cells[column.key]
											}
											notes={
												column.key === current ? notes[row.key] : undefined
											}
										/>
									</td>
								))}
							</tr>
						))}
						<tr>
							<td className="px-3 sm:px-4 py-3" />
							{columns.map((column) => (
								<td
									key={column.key}
									className={`px-3 sm:px-4 py-3 ${
										column.key === current ? CURRENT_CELL : ""
									}`}
								>
									<Action column={column} current={current} actions={actions} />
								</td>
							))}
						</tr>
					</tbody>
				</table>
			</TableShell>
		)}
		<div
			className={
				compact ? "grid gap-3 sm:grid-cols-3" : "md:hidden flex flex-col gap-3"
			}
			data-glass-table
		>
			{columns.map((column) => (
				<div
					key={column.key}
					aria-current={column.key === current ? "true" : undefined}
					className={`min-w-0 rounded-lg border p-3 flex flex-col gap-2 ${
						column.key === current
							? "border-primary-300 ring-1 ring-primary-300 dark:border-primary-700 dark:ring-primary-700"
							: "border-secondary-200 dark:border-secondary-600"
					}`}
				>
					<h3 className="text-base font-semibold text-secondary-900 dark:text-white">
						{columnTitle(column, current)}
					</h3>
					<dl
						className={`flex flex-col text-sm ${compact ? "gap-2" : "gap-1"}`}
					>
						{rows.map((row) => (
							<div
								key={row.key}
								className={compact ? "min-w-0" : "flex justify-between gap-3"}
							>
								<dt
									className={`text-secondary-500 dark:text-secondary-400 ${compact ? "text-xs" : ""}`}
								>
									{row.label}
								</dt>
								<dd
									className={`text-secondary-900 dark:text-white break-words ${compact ? "" : "text-right"}`}
								>
									<CellText
										text={
											(column.key === current && currentCells[row.key]) ||
											row.cells[column.key]
										}
										notes={column.key === current ? notes[row.key] : undefined}
									/>
								</dd>
							</div>
						))}
					</dl>
					<div className="mt-auto pt-1">
						<Action column={column} current={current} actions={actions} />
					</div>
				</div>
			))}
		</div>
	</div>
);

export default PlanComparison;
