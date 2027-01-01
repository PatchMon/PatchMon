import {
	Gauge,
	History,
	Info,
	RefreshCw,
	RotateCcw,
	ScanSearch,
	Search,
	ShieldAlert,
	Siren,
	Wrench,
} from "lucide-react";
import { useMemo, useRef, useState } from "react";
import CardLinkIcon, {
	ChartCardHeader,
} from "../../components/ui/CardLinkIcon";
import FillView from "../../components/ui/FillView";
import FitTable, { useTableRows } from "../../components/ui/FitTable";
import PlusTip from "../../components/ui/PlusTip";
import StatPill, { statTone } from "../../components/ui/StatPill";
import TableShell from "../../components/ui/TableShell";
import { useColumnChoice } from "../../hooks/useColumnChoice";
import { useFitRows } from "../../hooks/useFitRows";
import { formatDate } from "../../utils/api";
import { timeAgo } from "../../utils/securityCoverage";
import { isClientInventory } from "../msp/client/vulnScope";
import { FindingsList } from "./ExposureTab";
import { fixLabel } from "./fixState";
import { FirewallBadge } from "./HostsTab";
import { INVENTORY_SECTIONS, InventorySection } from "./InventorySections";
import { LimitTip, riskTip } from "./limitTips";
import {
	ClearFilters,
	ColumnsButton,
	listFilter,
	SeveritySelect,
	severityFilter,
} from "./listControls";
import { BOARD_QUERY, WhatToDoNext } from "./OverviewTab";
import { PanelTitle } from "./panelParts";
import SidePanel, { usePanelSteps } from "./SidePanel";
import {
	EarlierMark,
	EmptyState,
	FixNoteTip,
	KevMark,
	SearchBox,
	SeverityBadge,
	StatusBadge,
	useUrlSearch,
} from "./shared";
import { sortRows } from "./sortable";
import { useListParams } from "./useListParams";
import {
	atLeast,
	formatCvss,
	formatEpss,
	hostLimitText,
	incompleteLabel,
	notCheckedText,
	nothingFoundText,
	packageMayLack,
	resultsFromText,
	riskMeta,
	severityRank,
	showsIncomplete,
	sortListening,
} from "./vulnUtils";

const PREFIX = "v_";

const COLUMNS = [
	{
		id: "cve",
		label: "CVE",
		sort: "cve",
		width: 158,
		opens: true,
		cell: (v) => <span className="font-mono">{v.cve_id}</span>,
		after: (v) =>
			v.kev && (
				<span className="ml-1.5 inline-flex flex-shrink-0">
					<KevMark />
				</span>
			),
	},
	{
		id: "package",
		label: "Package",
		sort: "package",
		min: 130,
		className: "font-mono",
		text: (v) => v.package,
		cell: (v) => v.package,
	},
	{
		id: "severity",
		label: "Severity",
		sort: "severity",
		width: 118,
		cell: (v) => <SeverityBadge severity={v.severity} />,
	},
	{
		id: "cvss",
		label: "CVSS",
		sort: "cvss",
		width: 74,
		className: "tabular-nums",
		cell: (v) => formatCvss(v.cvss),
	},
	{
		id: "epss",
		label: "EPSS",
		sort: "epss",
		width: 74,
		drop: 1,
		className: "tabular-nums",
		cell: (v) => formatEpss(v.epss),
	},
	{
		id: "installed",
		label: "Installed",
		min: 150,
		drop: 3,
		className: "font-mono text-xs",
		text: (v) => v.installed_version,
		cell: (v) => v.installed_version || "-",
	},
	{
		id: "fixed",
		label: "Fixed in",
		min: 150,
		drop: 2,
		className: "font-mono text-xs",
		text: (v) => v.fixed_version,
		cell: (v) => v.fixed_version || "-",
	},
	{
		id: "fix",
		label: "Fix",
		sort: "fix",
		width: 194,
		cell: (v) => <StatusBadge status={v.status} />,
		after: (v) => <FixNoteTip text={v.fix_note} />,
	},
];

const SORTS = {
	cve: (v) => v.cve_id,
	package: (v) => v.package,
	severity: (v) => severityRank(v.severity),
	cvss: (v) => v.cvss,
	epss: (v) => v.epss,
	fix: (v) => v.status,
};

const vulnKey = (v) =>
	`${v.cve_id}|${v.package}|${v.source || ""}|${v.source_package || ""}|${v.installed_version || ""}`;

const VulnMobileCard = ({ row, onOpen }) => (
	<button
		type="button"
		onClick={() => onOpen(row.cve_id)}
		className="w-full text-left space-y-2"
	>
		<span className="flex items-center justify-between gap-2">
			<span className="font-mono text-base font-semibold text-primary-700 dark:text-primary-300">
				{row.cve_id}
			</span>
			<SeverityBadge severity={row.severity} />
		</span>
		<span className="flex flex-wrap items-center gap-2">
			{row.kev && <KevMark />}
			<StatusBadge status={row.status} />
		</span>
		<span className="block font-mono text-xs text-secondary-600 dark:text-white/80 [overflow-wrap:anywhere]">
			{row.package} {row.installed_version}
			{row.fixed_version ? ` → ${row.fixed_version}` : ""}
		</span>
		{row.fix_note && (
			<span className="block text-xs text-secondary-600 dark:text-white/80">
				{row.fix_note}
			</span>
		)}
	</button>
);

const HostCves = ({ hostId, host, vulns, title, cveId, onOpenCve, empty }) => {
	const params = useListParams({
		ascending: ["cve", "package"],
		prefix: PREFIX,
	});
	const [search, setSearch, urlSearch] = useUrlSearch(
		`${PREFIX}q`,
		`${PREFIX}page`,
	);
	const areaRef = useRef(null);
	const pageSize = useTableRows(areaRef, { min: 1, fallback: 10 });
	const choice = useColumnChoice("vuln-host-cves", COLUMNS);
	const q = urlSearch.toLowerCase();
	const severity = params.get("severity");
	const status = params.get("status");
	const field = params.sort?.field;
	const order = params.sort?.order;
	const filtered = useMemo(() => {
		const has = (value, list) => !list || list.split(",").includes(value);
		const kept = vulns.filter(
			(v) =>
				has(v.severity, severity) &&
				has(v.status, status) &&
				(!q || `${v.cve_id} ${v.package}`.toLowerCase().includes(q)),
		);
		return SORTS[field] ? sortRows(kept, SORTS[field], order) : kept;
	}, [vulns, severity, status, q, field, order]);
	const size = pageSize || 1;
	const shown = filtered.slice((params.page - 1) * size, params.page * size);

	usePanelSteps({
		openKey: cveId,
		keys: [...new Set(shown.map((v) => v.cve_id))],
		page: params.page,
		pages: Math.max(1, Math.ceil(filtered.length / size)),
		onPage: params.setPage,
		onOpen: onOpenCve,
	});

	const filters = {
		severity: severityFilter(params),
		fix: listFilter(
			params,
			"status",
			[...new Set(vulns.map((v) => v.status))].sort(),
			fixLabel,
		),
	};
	return (
		<section
			aria-label={title}
			className="card min-h-0 flex-1 px-4 pt-3 pb-2 flex flex-col"
		>
			<div className="mb-2 flex flex-shrink-0 flex-wrap items-center justify-between gap-2">
				<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
					{title}
					{vulns.length > 0 && <EarlierMark row={host} />}
					<LimitTip text={hostLimitText(host)} />
				</h3>
				{vulns.length > 0 && (
					<div className="flex flex-wrap items-center gap-2 max-sm:w-full">
						<ClearFilters
							show={Boolean(severity || status || urlSearch)}
							onClear={() => {
								setSearch("");
								params.set({ q: null, severity: null, status: null });
							}}
						/>
						<div className="flex w-full sm:w-56">
							<SearchBox
								value={search}
								onChange={setSearch}
								placeholder="Search CVE or package"
								compact
							/>
						</div>
						<SeveritySelect params={params} />
						<ColumnsButton choice={choice} iconOnly />
						<CardLinkIcon
							to={`/vulnerabilities?tab=cves&host_id=${encodeURIComponent(hostId)}`}
							label="All CVEs of this host in Vulnerabilities"
						/>
					</div>
				)}
			</div>
			<FitTable
				areaRef={areaRef}
				pageSize={pageSize}
				label="CVEs on this host"
				columns={choice.visible.map((c) =>
					filters[c.id] ? { ...c, filter: filters[c.id] } : c,
				)}
				dropsColumns={choice.isDefault}
				rows={shown}
				rowKey={vulnKey}
				rowLabel={(v) => v.cve_id}
				total={filtered.length}
				moreThan={hostLimitText(host) ?? undefined}
				page={params.page}
				onPage={params.setPage}
				one="affected package"
				many="affected packages"
				sort={params.sort}
				onSort={params.onSort}
				onOpen={(v) => onOpenCve(v.cve_id)}
				openKey={cveId && vulnKey(shown.find((v) => v.cve_id === cveId) ?? {})}
				renderCard={(v) => <VulnMobileCard row={v} onOpen={onOpenCve} />}
			>
				{vulns.length === 0 ? (
					empty
				) : filtered.length === 0 ? (
					<EmptyState icon={Search} title="No CVEs match your filters" />
				) : null}
			</FitTable>
		</section>
	);
};

const CELL = "px-2 text-sm text-secondary-900 dark:text-white";
const HEAD =
	"px-2 py-1.5 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap";

export const reachableFrom = (firewall) => {
	const blocks =
		firewall?.active &&
		!["allow", "accept"].includes(firewall.default_inbound ?? "");
	return blocks ? "Where the firewall allows" : "Everywhere";
};

const Reachable = ({ host, listening, firewall, findings, onOpen }) => {
	const areaRef = useRef(null);
	const fit = useFitRows(areaRef, {
		row: 36,
		head: 30,
		rowSelector: "tbody > tr",
		headSelector: "thead",
		fallback: 5,
		phone: 5,
		query: BOARD_QUERY,
	});
	const ports = useMemo(() => {
		const seen = new Map();
		for (const l of sortListening(listening)) {
			const key = `${l.proto}/${l.port}`;
			if (l.public && !seen.has(key)) seen.set(key, l);
		}
		return [...seen.entries()];
	}, [listening]);
	const from = reachableFrom(firewall);
	return (
		<section
			aria-label="Reachable from the network"
			className="card min-h-0 p-4 flex flex-col"
		>
			<ChartCardHeader
				title="Reachable from the network"
				link={{
					onClick: onOpen,
					label: "All exposure details",
				}}
			>
				<span className="text-xs text-secondary-500 dark:text-white/70">
					Firewall
				</span>
				<FirewallBadge firewall={firewall} />
				{findings > 0 && (
					<button
						type="button"
						onClick={onOpen}
						aria-haspopup="dialog"
						className="text-sm text-primary-600 dark:text-primary-400 hover:underline whitespace-nowrap min-h-[44px] sm:min-h-0"
					>
						{findings.toLocaleString("en-GB")}{" "}
						{findings === 1 ? "finding" : "findings"}
					</button>
				)}
			</ChartCardHeader>
			<div ref={areaRef} className="-mt-2 min-h-0 flex-1 lg:overflow-hidden">
				{ports.length === 0 ? (
					<p className="text-sm text-secondary-600 dark:text-white/80">
						No program on this host listens on a network address.
					</p>
				) : (
					<TableShell unbounded>
						<table
							aria-label="Reachable from the network"
							className="w-full table-fixed"
						>
							<colgroup>
								<col style={{ width: 84 }} />
								<col />
								<col style={{ width: 176 }} />
								<col style={{ width: 56 }} />
							</colgroup>
							<thead className="bg-secondary-50 dark:bg-secondary-700">
								<tr>
									<th className={HEAD}>Port</th>
									<th className={HEAD}>Program</th>
									<th className={HEAD}>Reachable from</th>
									<th className={HEAD}>CVEs</th>
								</tr>
							</thead>
							<tbody className="divide-y divide-secondary-200 dark:divide-secondary-600">
								{ports.slice(0, fit ?? 1).map(([key, l]) => {
									const program = [
										l.process || "Unknown",
										l.package && l.package !== l.process
											? `(${l.package})`
											: null,
									]
										.filter(Boolean)
										.join(" ");
									return (
										<tr key={key} className="h-9">
											<td className={`${CELL} font-mono`}>
												{l.port}/{l.proto}
											</td>
											<td className={`${CELL} truncate`} title={program}>
												{program}
											</td>
											<td className={`${CELL} truncate`} title={from}>
												{from}
											</td>
											<td
												className={`${CELL} tabular-nums ${l.cves ? "font-semibold text-danger-600 dark:text-danger-400" : ""}`}
											>
												{atLeast(l.cves)}
												{packageMayLack(host, l.package) && (
													<PlusTip
														side="left"
														number={atLeast(l.cves)}
														text={hostLimitText(host)}
													/>
												)}
											</td>
										</tr>
									);
								})}
							</tbody>
						</table>
					</TableShell>
				)}
			</div>
		</section>
	);
};

const ExposurePanel = ({ view, host, clientMode, onClose }) => {
	const lists = {
		listening: (view.listening || []).map((l) => ({
			...l,
			cves_incomplete: packageMayLack(view.host, l.package),
		})),
		firewall: view.firewall ? [{ ...view.firewall, ...host }] : [],
		users: view.users || [],
		websites: view.websites || [],
		unmanaged: view.unmanaged || [],
	};
	const findings = view.findings || [];
	return (
		<SidePanel
			wide="max"
			title={`Exposure of ${host.hostname}`}
			closeLabel="Close exposure"
			onClose={onClose}
		>
			{findings.length > 0 && (
				<section className="space-y-3">
					<PanelTitle>Findings ({findings.length})</PanelTitle>
					<FindingsList
						allNames={!clientMode}
						rows={findings.map((f) => ({
							...f,
							host_id: f.host_id || host.host_id,
							hostname: f.hostname || host.hostname,
						}))}
					/>
				</section>
			)}
			{INVENTORY_SECTIONS.filter(
				(s) => !clientMode || isClientInventory(s),
			).map((s) => (
				<section key={s.id} aria-label={s.label} className="space-y-3">
					<PanelTitle>
						{s.label}
						{s.id !== "firewall" && ` (${lists[s.id].length})`}
					</PanelTitle>
					{lists[s.id].length === 0 ? (
						<p className="text-sm text-secondary-500 dark:text-white/70">
							Nothing reported.
						</p>
					) : (
						<InventorySection kind={s.id} rows={lists[s.id]} />
					)}
				</section>
			))}
		</SidePanel>
	);
};

const Notes = ({ notes }) => {
	const [open, setOpen] = useState(false);
	if (notes.length === 0) return null;
	return (
		<div className="card flex flex-shrink-0 items-start gap-2 px-3 py-2 text-sm">
			<Info className="mt-0.5 h-4 w-4 flex-shrink-0 text-warning-600 dark:text-warning-400" />
			<div className="min-w-0 flex-1">
				{notes.map((n, i) => (
					<p
						key={n.key}
						className={`${i > 0 ? "lg:[@media(max-height:799px)]:hidden " : ""}lg:truncate [overflow-wrap:anywhere] ${n.warning ? "text-warning-700 dark:text-warning-300" : "text-secondary-600 dark:text-white/80"}`}
					>
						{n.text}
					</p>
				))}
			</div>
			<button
				type="button"
				onClick={() => setOpen(true)}
				aria-haspopup="dialog"
				className="hidden lg:inline text-sm text-primary-600 dark:text-primary-400 hover:underline whitespace-nowrap"
			>
				{notes.length > 1 ? `Read all (${notes.length})` : "Read all"}
			</button>
			{open && (
				<SidePanel
					title="About the scan of this host"
					closeLabel="Close notes"
					onClose={() => setOpen(false)}
				>
					{notes.map((n) => (
						<p
							key={n.key}
							className="text-sm text-secondary-700 dark:text-white/90 [overflow-wrap:anywhere]"
						>
							{n.text}
						</p>
					))}
				</SidePanel>
			)}
		</div>
	);
};

const HostVulnBoard = ({
	hostId,
	view,
	name,
	vulns,
	actions,
	actionsQuery,
	todo,
	clientMode,
	notes,
	scan,
	onRefresh,
	refreshing,
	cveId,
	onOpenCve,
	onOpenAction,
	emptyCves,
}) => {
	const [exposureOpen, setExposureOpen] = useState(false);
	const host = view?.host || {};
	const unknown = Boolean(host.not_checked);
	const incomplete = showsIncomplete(host);
	const more = Boolean(host.counts_incomplete);
	const limit = unknown ? null : hostLimitText(host);
	const tipOf = (n) =>
		limit && { tip: <PlusTip number={atLeast(n)} text={limit} /> };
	const count = (value) =>
		unknown && !Number(value) ? "-" : atLeast(value, more);
	const risk = Math.round(Number(host.risk) || 0);
	const actionsPath = `/vulnerabilities?tab=actions&host_id=${encodeURIComponent(hostId)}`;

	return (
		<FillView query={BOARD_QUERY} min={500} className="flex flex-col gap-3">
			<div className="flex flex-shrink-0 flex-col gap-2 lg:flex-row lg:items-center">
				<div
					className={`grid min-w-0 flex-1 grid-cols-2 gap-2 md:grid-cols-3 ${host.kev > 0 ? "lg:grid-cols-6" : "lg:grid-cols-5"}`}
				>
					<StatPill
						icon={Gauge}
						iconClass={unknown ? undefined : riskMeta(risk).text}
						label="Risk score"
						short="Risk"
						value={unknown ? notCheckedText(host) : risk}
						valueClass={unknown ? undefined : riskMeta(risk).text}
						suffix={unknown ? undefined : "of 100"}
						{...(limit && { tip: riskTip(risk).tip })}
					/>
					<StatPill
						icon={ShieldAlert}
						{...statTone(host.critical > 0, "danger")}
						label="Critical"
						value={limit ? atLeast(host.critical) : count(host.critical)}
						{...tipOf(host.critical)}
						suffix={`${count(host.high)} high`}
					/>
					{host.kev > 0 && (
						<StatPill
							icon={Siren}
							{...statTone(true, "danger")}
							label="Known exploited"
							short="KEV"
							value={limit ? atLeast(host.kev) : count(host.kev)}
							{...tipOf(host.kev)}
						/>
					)}
					<StatPill
						icon={Wrench}
						iconClass="text-success-600"
						label="Fix available"
						short="Fixable"
						value={limit ? atLeast(host.fixable) : count(host.fixable)}
						{...tipOf(host.fixable)}
					/>
					<StatPill
						icon={RotateCcw}
						{...statTone(host.reboot_pending)}
						label="Restart needed"
						short="Restart"
						value={host.reboot_pending ? "Yes" : "No"}
					/>
					<StatPill
						icon={History}
						label="Last scan"
						short="Scan"
						{...(incomplete ? statTone(true) : {})}
						value={timeAgo(host.last_scan_at) ?? "Never"}
						suffix={incomplete ? "Incomplete" : undefined}
						title={
							[
								host.last_scan_at && formatDate(host.last_scan_at),
								incomplete && incompleteLabel(host),
								incomplete && resultsFromText(host),
							]
								.filter(Boolean)
								.join(". ") || undefined
						}
					/>
				</div>
				<div className="flex flex-shrink-0 items-center gap-2">
					<button
						type="button"
						onClick={onRefresh}
						disabled={refreshing}
						aria-label="Refresh host vulnerabilities"
						className="btn-outline p-0 h-[38px] w-[38px] min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 disabled:opacity-50"
					>
						<RefreshCw
							className={`h-4 w-4 ${refreshing ? "animate-spin" : ""}`}
						/>
					</button>
					{scan && (
						<button
							type="button"
							onClick={scan.run}
							disabled={scan.disabled}
							aria-describedby={scan.describedBy}
							className="btn-outline gap-2 h-[38px] min-h-[44px] md:min-h-0 whitespace-nowrap disabled:opacity-50"
						>
							<ScanSearch className="h-4 w-4" />
							{scan.label}
						</button>
					)}
				</div>
			</div>
			<Notes notes={notes} />
			<div
				className={`grid flex-shrink-0 grid-cols-1 gap-3 lg:h-[36%] ${clientMode ? "" : "lg:grid-cols-2"}`}
			>
				{!clientMode && (
					<WhatToDoNext
						title="What to do on this host"
						rows={actions}
						isLoading={actionsQuery.isLoading}
						error={actionsQuery.error}
						onRetry={actionsQuery.refetch}
						todo={todo}
						onOpen={onOpenAction}
						linkTo={actionsPath}
						showHosts={false}
						emptyText={
							unknown
								? "Nothing is known yet: this host is not checked."
								: more
									? nothingFoundText(host)
									: "Nothing to do on this host right now."
						}
						known={!unknown && !more}
					/>
				)}
				<Reachable
					host={unknown ? null : host}
					listening={view?.listening}
					firewall={view?.firewall || host.firewall}
					findings={(view?.findings || []).length}
					onOpen={() => setExposureOpen(true)}
				/>
			</div>
			<HostCves
				hostId={hostId}
				host={host}
				vulns={vulns}
				title={
					unknown && vulns.length === 0
						? "CVEs on this host"
						: `CVEs on this host (${count(new Set(vulns.map((v) => v.cve_id)).size)})`
				}
				cveId={cveId}
				onOpenCve={onOpenCve}
				empty={emptyCves}
			/>
			{exposureOpen && (
				<ExposurePanel
					view={view}
					host={{ host_id: hostId, hostname: name }}
					clientMode={clientMode}
					onClose={() => setExposureOpen(false)}
				/>
			)}
		</FillView>
	);
};

export default HostVulnBoard;
