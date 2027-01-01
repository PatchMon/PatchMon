import { useInfiniteQuery, useQueries, useQuery } from "@tanstack/react-query";
import {
	Cpu,
	EyeOff,
	Globe,
	Network,
	Search,
	Server,
	Shield,
	ShieldCheck,
	Users,
} from "lucide-react";
import { useMemo, useRef } from "react";
import { Link } from "react-router-dom";
import { useGlassSegmented } from "../../components/glass/useGlassSegmented";
import FitTable, { useTableRows } from "../../components/ui/FitTable";
import LoadingBlock from "../../components/ui/LoadingBlock";
import TableShell from "../../components/ui/TableShell";
import { useColumnChoice } from "../../hooks/useColumnChoice";
import { clientVulnHosts } from "../msp/client/vulnScope";
import { useClientMode } from "../msp/useClientMode";
import { ExposedBadge, FirewallBadge } from "./HostsTab";
import { certDays, unmanagedIdentity } from "./InventorySections";
import {
	ClearFilters,
	ColumnsButton,
	HostScopeSelect,
	SeveritySelect,
	severityFilter,
	useHostScope,
} from "./listControls";
import { PanelTitle } from "./panelParts";
import SidePanel, { usePanelSteps } from "./SidePanel";
import {
	Chip,
	EmptyState,
	ErrorPanel,
	RelativeTime,
	SearchBox,
	SeverityBadge,
	ShortTime,
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
	useUrlSearch,
} from "./shared";
import { sortRows } from "./sortable";
import { useListParams } from "./useListParams";
import { useVulnCoverage } from "./useVulnCoverage";
import { vulnAPI, vulnKeys } from "./vulnApi";
import { certLabel, certTone, severityRank } from "./vulnUtils";

export const FINDING_KINDS = [
	{
		id: "port",
		label: "Ports",
		icon: Network,
		empty: "No exposed or risky listening ports.",
	},
	{
		id: "firewall",
		label: "Firewall",
		icon: Shield,
		empty: "Every scanned host has an active firewall.",
	},
	{
		id: "user",
		label: "Users",
		icon: Users,
		empty: "No stale or insecure accounts were found.",
	},
	{
		id: "website",
		label: "Websites",
		icon: Globe,
		empty: "No website or certificate problems were found.",
	},
	{
		id: "unmanaged",
		label: "Blind spots",
		icon: EyeOff,
		empty:
			"Every running program belongs to a package or is a PatchMon agent this server knows.",
	},
	{
		id: "kernel",
		label: "Kernel",
		icon: Cpu,
		empty: "Every host runs its newest installed kernel.",
	},
];

export const findingContext = (f) => {
	const d = f?.data || {};
	switch (f?.kind) {
		case "port":
			return [
				d.port ? `${d.port}/${d.proto || "tcp"}` : null,
				d.address,
				d.process,
				d.package ? `(${d.package})` : null,
			]
				.filter(Boolean)
				.join(" ");
		case "user":
			return [
				d.name ?? d.user,
				d.uid !== undefined ? `uid ${d.uid}` : null,
				d.shell,
			]
				.filter(Boolean)
				.join(", ");
		case "website":
			return [
				(d.server_names || []).join(", "),
				d.server_names_total > (d.server_names || []).length
					? `and ${d.server_names_total - d.server_names.length} more,`
					: null,
				d.server,
				d.server_version,
			]
				.filter(Boolean)
				.join(" ");
		case "unmanaged":
			return [
				d.path,
				Number(d.cves) > 0 ? `${d.cves} CVEs` : null,
				d.purls ? unmanagedIdentity(d) : null,
			]
				.filter(Boolean)
				.join(", ");
		case "kernel":
			return [
				d.running ? `running ${d.running}` : null,
				d.newest ? `newest ${d.newest}` : null,
			]
				.filter(Boolean)
				.join(", ");
		case "firewall":
			return [
				d.backend,
				d.default_inbound ? `inbound ${d.default_inbound}` : null,
			]
				.filter(Boolean)
				.join(", ");
		default:
			return f?.ref || "";
	}
};

const sortFindings = (rows) =>
	[...rows].sort(
		(a, b) =>
			severityRank(b.severity) - severityRank(a.severity) ||
			String(a.hostname || "").localeCompare(String(b.hostname || "")),
	);

const findingKey = (f) => `${f.host_id}-${f.kind}-${f.ref ?? f.title}`;

const ServerNames = ({ finding }) => {
	const total = finding.data?.server_names_total;
	const names = useInfiniteQuery({
		queryKey: vulnKeys.serverNames(finding),
		queryFn: ({ pageParam }) => vulnAPI.getServerNames(finding, pageParam),
		initialPageParam: 1,
		getNextPageParam: (last) =>
			last.page * last.page_size < last.total ? last.page + 1 : undefined,
		enabled: false,
	});
	const shown = finding.data?.server_names?.length ?? 0;
	if (finding.kind !== "website" || !(total > shown)) return null;
	const loaded = (names.data?.pages || []).flatMap((p) => p.items);
	const rest = loaded.slice(shown);
	const done = names.data && !names.hasNextPage;
	return (
		<div className="basis-full space-y-1">
			{rest.length > 0 && (
				<p className="max-h-60 overflow-auto">{rest.join(", ")}</p>
			)}
			{done ? (
				loaded.length < total && (
					<p>
						The first {loaded.length} of {total} names are stored.
					</p>
				)
			) : (
				<button
					type="button"
					onClick={() => names.fetchNextPage()}
					disabled={names.isFetching}
					className="text-primary-700 dark:text-primary-300 hover:underline min-h-[44px] md:min-h-0 disabled:opacity-50"
				>
					{loaded.length > 0 ? "Show more names" : `Show all ${total} names`}
				</button>
			)}
			{names.error && <p>Could not load the names. Try again.</p>}
		</div>
	);
};

const HostLink = ({ row }) => (
	<Link
		to={`/hosts/${row.host_id}?tab=vulnerabilities`}
		className="font-mono text-primary-700 dark:text-primary-300 hover:underline"
	>
		{row.hostname || row.host_id}
	</Link>
);

const CertBadge = ({ finding }) => {
	if (finding.kind !== "website") return null;
	const d = finding.data || {};
	if (!d.tls && !d.not_after && d.days_left === undefined) return null;
	const days = certDays(d);
	return (
		<span className={`${certTone(days)} whitespace-nowrap`}>
			{certLabel(days)}
		</span>
	);
};

export const FindingsList = ({ rows, allNames = true }) => {
	const sorted = sortFindings(rows);
	return (
		<>
			<TableShell className="hidden md:block">
				<table className={TABLE_CLASS}>
					<thead className={THEAD_CLASS}>
						<tr>
							<th className={TH_CLASS}>Severity</th>
							<th className={TH_CLASS}>Host</th>
							<th className={TH_CLASS}>Finding</th>
							<th className={TH_CLASS}>Where</th>
							<th className={TH_CLASS}>First seen</th>
						</tr>
					</thead>
					<tbody className={TBODY_CLASS}>
						{sorted.map((f) => (
							<tr
								key={findingKey(f)}
								className={
									f.severity === "critical"
										? "bg-danger-50 dark:bg-danger-900/20"
										: "row-hover"
								}
							>
								<td className={TD_CLASS}>
									<SeverityBadge severity={f.severity} />
								</td>
								<td className={`${TD_CLASS} whitespace-nowrap`}>
									<HostLink row={f} />
								</td>
								<td className={`${TD_CLASS} min-w-[16rem] max-w-lg`}>
									<p className="font-medium">{f.title}</p>
									{f.detail && (
										<p className="text-xs text-secondary-600 dark:text-white/70 mt-0.5">
											{f.detail}
										</p>
									)}
								</td>
								<td
									className={`${TD_CLASS} font-mono text-xs [overflow-wrap:anywhere] max-w-xs`}
								>
									<div className="flex flex-wrap items-center gap-2">
										<span>{findingContext(f) || "-"}</span>
										<CertBadge finding={f} />
										{allNames && <ServerNames finding={f} />}
									</div>
								</td>
								<td
									className={`${TD_CLASS} whitespace-nowrap text-secondary-600 dark:text-white/80`}
								>
									<RelativeTime value={f.first_seen} fallback="-" />
								</td>
							</tr>
						))}
					</tbody>
				</table>
			</TableShell>
			<ul className="md:hidden space-y-3" data-glass-table>
				{sorted.map((f) => (
					<li
						key={findingKey(f)}
						className={`card p-4 space-y-2 ${f.severity === "critical" ? "ring-2 ring-danger-500" : ""}`}
					>
						<div className="flex items-start justify-between gap-2">
							<p className="text-sm font-medium text-secondary-900 dark:text-white">
								{f.title}
							</p>
							<SeverityBadge severity={f.severity} />
						</div>
						<HostLink row={f} />
						{f.detail && (
							<p className="text-sm text-secondary-600 dark:text-white/80">
								{f.detail}
							</p>
						)}
						{findingContext(f) && (
							<p className="font-mono text-xs text-secondary-500 dark:text-white/70 [overflow-wrap:anywhere]">
								{findingContext(f)}
							</p>
						)}
						<CertBadge finding={f} />
						{allNames && (
							<div className="font-mono text-xs text-secondary-500 dark:text-white/70 [overflow-wrap:anywhere]">
								<ServerNames finding={f} />
							</div>
						)}
					</li>
				))}
			</ul>
		</>
	);
};

const FINDING_COLUMNS = [
	{
		id: "severity",
		label: "Severity",
		sort: "severity",
		width: 118,
		cell: (f) => <SeverityBadge severity={f.severity} />,
	},
	{
		id: "finding",
		label: "Finding",
		sort: "finding",
		min: 220,
		text: (f) => f.title,
		opens: true,
		cell: (f) => <span className="font-medium">{f.title}</span>,
	},
	{
		id: "host",
		label: "Host",
		sort: "host",
		width: 190,
		text: (f) => f.hostname,
		cell: (f) => <HostLink row={f} />,
	},
	{
		id: "where",
		label: "Where",
		min: 180,
		drop: 1,
		className: "font-mono text-xs",
		text: findingContext,
		cell: (f) => findingContext(f) || "-",
	},
	{
		id: "certificate",
		label: "Certificate",
		sort: "certificate",
		width: 140,
		kind: "website",
		cell: (f) => <CertBadge finding={f} />,
	},
	{
		id: "first_seen",
		label: "First seen",
		sort: "first_seen",
		width: 120,
		drop: 2,
		cell: (f) => <ShortTime value={f.first_seen} fallback="-" />,
	},
];

const FINDING_SORTS = {
	severity: (f) => severityRank(f.severity),
	finding: (f) => f.title,
	host: (f) => f.hostname,
	certificate: (f) => certDays(f.data || {}),
	first_seen: (f) => (f.first_seen ? new Date(f.first_seen).getTime() : null),
};

const FIREWALL_COLUMNS = [
	{
		id: "host",
		label: "Host",
		sort: "host",
		min: 200,
		text: (h) => h.hostname,
		cell: (h) => <HostLink row={h} />,
	},
	{
		id: "firewall",
		label: "Firewall",
		sort: "firewall",
		width: 150,
		cell: (h) => <FirewallBadge firewall={h.firewall} />,
	},
	{
		id: "exposed",
		label: "Exposed",
		sort: "exposed",
		width: 120,
		cell: (h) => <ExposedBadge exposed={h.exposed} />,
	},
	{
		id: "findings",
		label: "Findings",
		min: 240,
		text: (h) => h.titles,
		cell: (h) => h.titles || "-",
	},
];

const FIREWALL_SORTS = {
	host: (h) => h.hostname,
	firewall: (h) => Number(Boolean(h.firewall?.active)),
	exposed: (h) => Number(Boolean(h.exposed)),
};

const FIREWALL_HOSTS = "firewall_hosts";

const FindingPanel = ({ finding, allNames, onClose }) => (
	<SidePanel
		title={finding.title}
		closeLabel="Close finding details"
		onClose={onClose}
		badges={
			<>
				<SeverityBadge severity={finding.severity} />
				<CertBadge finding={finding} />
			</>
		}
	>
		{finding.detail && (
			<p className="text-sm text-secondary-700 dark:text-white/90">
				{finding.detail}
			</p>
		)}
		<section>
			<PanelTitle>Host</PanelTitle>
			<HostLink row={finding} />
		</section>
		{findingContext(finding) && (
			<section>
				<PanelTitle>Where</PanelTitle>
				<div className="font-mono text-xs text-secondary-700 dark:text-white/90 [overflow-wrap:anywhere]">
					{findingContext(finding)}
					{allNames && <ServerNames finding={finding} />}
				</div>
			</section>
		)}
		<p className="text-sm text-secondary-500 dark:text-white/70">
			First seen <RelativeTime value={finding.first_seen} fallback="-" />
		</p>
	</SidePanel>
);

const FindingMobileCard = ({ finding, onOpen }) => (
	<div className="space-y-2">
		<div className="flex items-start justify-between gap-2">
			<button
				type="button"
				onClick={() => onOpen(finding)}
				className="text-left text-sm font-medium text-secondary-900 dark:text-white min-h-[44px]"
			>
				{finding.title}
			</button>
			<SeverityBadge severity={finding.severity} />
		</div>
		<HostLink row={finding} />
		<p className="font-mono text-xs text-secondary-500 dark:text-white/70 [overflow-wrap:anywhere]">
			{findingContext(finding)}
		</p>
		<CertBadge finding={finding} />
	</div>
);

const ExposureTab = ({
	section,
	onSection,
	kinds = FINDING_KINDS,
	allNames = true,
}) => {
	const views = kinds.flatMap((k) =>
		k.id === "firewall"
			? [k, { id: FIREWALL_HOSTS, label: "Firewall per host", icon: Server }]
			: [k],
	);
	const active = views.some((k) => k.id === section) ? section : "port";
	const perHost = active === FIREWALL_HOSTS;
	const kind = perHost ? "firewall" : active;
	const params = useListParams({ ascending: ["finding", "host", "firewall"] });
	const clientMode = useClientMode();
	const scope = useHostScope(params);
	const [search, setSearch, urlSearch] = useUrlSearch("q");
	const seg = useGlassSegmented([active]);
	const areaRef = useRef(null);
	const pageSize = useTableRows(areaRef);
	const coverage = useVulnCoverage({ scope: "exposure" });
	const findingColumns = useColumnChoice("vuln-findings", FINDING_COLUMNS);
	const firewallColumns = useColumnChoice("vuln-firewalls", FIREWALL_COLUMNS);
	const choice = perHost ? firewallColumns : findingColumns;
	const results = useQueries({
		queries: kinds.map((k) => ({
			queryKey: vulnKeys.findings(k.id),
			queryFn: () => vulnAPI.getFindings(k.id),
		})),
	});
	const hostsQ = useQuery({
		queryKey: vulnKeys.hosts,
		queryFn: vulnAPI.getHosts,
		enabled: kind === "firewall",
		select: clientMode ? clientVulnHosts : undefined,
	});
	const idx = kinds.findIndex((k) => k.id === kind);
	const current = results[idx];
	const findings = current?.data;
	const severity = params.get("severity");
	const q = urlSearch.toLowerCase();
	const field = params.sort?.field;
	const order = params.sort?.order;

	const all = useMemo(() => {
		if (!perHost) return sortFindings(findings || []);
		const titles = new Map();
		for (const f of findings || []) {
			titles.set(f.host_id, [...(titles.get(f.host_id) ?? []), f.title]);
		}
		return sortRows(
			(hostsQ.data || [])
				.filter((h) => h.scanned !== false)
				.map((h) => ({
					...h,
					titles: (titles.get(h.host_id) ?? []).join("; "),
				})),
			FIREWALL_SORTS.firewall,
			"asc",
		);
	}, [perHost, findings, hostsQ.data]);

	const filtered = useMemo(() => {
		const wanted = severity && !perHost ? severity.split(",") : null;
		const kept = all.filter(
			(f) =>
				(!scope.ids || scope.ids.has(f.host_id)) &&
				(!wanted || wanted.includes(f.severity)) &&
				(!q ||
					[f.title, f.detail, f.hostname, f.titles, findingContext(f)]
						.filter(Boolean)
						.join(" ")
						.toLowerCase()
						.includes(q)),
		);
		const by = (perHost ? FIREWALL_SORTS : FINDING_SORTS)[field];
		return by ? sortRows(kept, by, order) : kept;
	}, [all, perHost, scope.ids, severity, q, field, order]);

	const size = pageSize || 1;
	const shown = filtered.slice((params.page - 1) * size, params.page * size);
	const keyOf = perHost ? (h) => h.host_id : findingKey;
	const openRow = perHost
		? null
		: all.find((f) => findingKey(f) === params.get("finding"));
	const open = (key) => params.openPanel("finding", key);

	usePanelSteps({
		openKey: openRow && findingKey(openRow),
		keys: shown.map(keyOf),
		page: params.page,
		pages: Math.max(1, Math.ceil(filtered.length / size)),
		onPage: params.setPage,
		onOpen: open,
	});

	const source = perHost && !hostsQ.error ? hostsQ : current;
	const problem = scope.error && !scope.ids ? scope : source;
	let state = null;
	if (problem.error && (problem === scope || all.length === 0))
		state = <ErrorPanel error={problem.error} onRetry={problem.refetch} />;
	else if (!source.data || !findings || scope.isLoading)
		state = <LoadingBlock className="h-40" />;
	else if (all.length === 0)
		state = (
			<EmptyState
				icon={ShieldCheck}
				title={perHost ? "No scanned hosts yet" : "Nothing to fix here"}
				note={coverage}
			>
				{perHost ? null : kinds[idx].empty}
			</EmptyState>
		);
	else if (filtered.length === 0)
		state = <EmptyState icon={Search} title="Nothing matches your filters" />;

	const columns = choice.visible
		.filter((c) => !c.kind || c.kind === active)
		.map((c) =>
			c.id === "severity" ? { ...c, filter: severityFilter(params) } : c,
		);
	const noFilters = {
		q: null,
		severity: null,
		host_id: null,
		group_id: null,
	};

	return (
		<>
			<div className="card flex-shrink-0 px-3 py-2.5 flex flex-col gap-2.5">
				<div
					ref={seg.ref}
					className="flex flex-wrap gap-2 glass-segmented"
					data-tone="soft"
				>
					{seg.indicator}
					{views.map((v) => {
						const Icon = v.icon;
						const n = results[kinds.findIndex((k) => k.id === v.id)]?.data;
						return (
							<Chip
								key={v.id}
								active={active === v.id}
								onClick={() => onSection(v.id)}
								count={n?.length}
							>
								<Icon className="h-3.5 w-3.5" aria-hidden="true" />
								{v.label}
							</Chip>
						);
					})}
				</div>
				<div className="flex flex-col sm:flex-row sm:flex-wrap gap-2 sm:items-center">
					<div className="flex sm:min-w-[16rem] flex-1">
						<SearchBox
							value={search}
							onChange={setSearch}
							placeholder="Search findings or hosts"
							compact
						/>
					</div>
					<div className="grid grid-cols-2 gap-2 sm:contents">
						{!perHost && <SeveritySelect params={params} />}
						{!clientMode && <HostScopeSelect params={params} />}
						<ColumnsButton choice={choice} />
						<ClearFilters
							show={Object.keys(noFilters).some((k) => params.get(k))}
							onClear={() => {
								setSearch("");
								params.set(noFilters);
							}}
						/>
					</div>
				</div>
			</div>
			<div className="card min-h-0 flex-1 px-3 pt-3 pb-2 flex flex-col">
				<FitTable
					areaRef={areaRef}
					pageSize={pageSize}
					label={perHost ? "Firewall per host" : "Findings"}
					columns={columns}
					dropsColumns={choice.isDefault}
					rows={shown}
					rowKey={keyOf}
					rowLabel={(f) => f.title}
					total={filtered.length}
					page={params.page}
					onPage={params.setPage}
					one={perHost ? "host" : "finding"}
					many={perHost ? "hosts" : "findings"}
					sort={params.sort}
					onSort={params.onSort}
					onOpen={perHost ? undefined : (f) => open(findingKey(f))}
					openKey={openRow && findingKey(openRow)}
					renderCard={(row) =>
						perHost ? (
							<div className="space-y-2">
								<div className="flex items-center justify-between gap-2">
									<HostLink row={row} />
									<FirewallBadge firewall={row.firewall} />
								</div>
								<ExposedBadge exposed={row.exposed} />
							</div>
						) : (
							<FindingMobileCard
								finding={row}
								onOpen={(f) => open(findingKey(f))}
							/>
						)
					}
				>
					{state}
				</FitTable>
			</div>
			{openRow && (
				<FindingPanel
					key={findingKey(openRow)}
					finding={openRow}
					allNames={allNames}
					onClose={() => open(null)}
				/>
			)}
		</>
	);
};

export default ExposureTab;
