import { useInfiniteQuery, useQueries, useQuery } from "@tanstack/react-query";
import {
	Cpu,
	EyeOff,
	Globe,
	Network,
	Shield,
	ShieldCheck,
	Users,
} from "lucide-react";
import { useMemo } from "react";
import { Link } from "react-router-dom";
import { useGlassSegmented } from "../../components/glass/useGlassSegmented";
import LoadingBlock from "../../components/ui/LoadingBlock";
import TableShell from "../../components/ui/TableShell";
import { ExposedBadge, FirewallBadge } from "./HostsTab";
import { certDays, unmanagedIdentity } from "./InventorySections";
import {
	Chip,
	EmptyState,
	ErrorPanel,
	RelativeTime,
	SeverityBadge,
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
} from "./shared";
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

const FirewallHosts = ({ hosts, findings }) => {
	const byHost = useMemo(() => {
		const m = new Map();
		for (const f of findings) {
			if (!m.has(f.host_id)) m.set(f.host_id, []);
			m.get(f.host_id).push(f);
		}
		return m;
	}, [findings]);
	const rows = [...hosts]
		.filter((h) => h.scanned !== false)
		.sort(
			(a, b) =>
				Number(Boolean(a.firewall?.active)) -
					Number(Boolean(b.firewall?.active)) ||
				String(a.hostname || "").localeCompare(String(b.hostname || "")),
		);
	if (rows.length === 0) return null;
	return (
		<div className="space-y-3">
			<h4 className="text-sm font-medium text-secondary-900 dark:text-white">
				Firewall per host
			</h4>
			<TableShell className="hidden md:block">
				<table className={TABLE_CLASS}>
					<thead className={THEAD_CLASS}>
						<tr>
							<th className={TH_CLASS}>Host</th>
							<th className={TH_CLASS}>Firewall</th>
							<th className={TH_CLASS}>Exposed</th>
							<th className={TH_CLASS}>Findings</th>
						</tr>
					</thead>
					<tbody className={TBODY_CLASS}>
						{rows.map((h) => (
							<tr key={h.host_id} className="row-hover">
								<td className={TD_CLASS}>
									<HostLink row={h} />
								</td>
								<td className={TD_CLASS}>
									<FirewallBadge firewall={h.firewall} />
								</td>
								<td className={TD_CLASS}>
									<ExposedBadge exposed={h.exposed} />
								</td>
								<td className={`${TD_CLASS} text-xs`}>
									{(byHost.get(h.host_id) || [])
										.map((f) => f.title)
										.join("; ") || "-"}
								</td>
							</tr>
						))}
					</tbody>
				</table>
			</TableShell>
			<ul className="md:hidden space-y-3" data-glass-table>
				{rows.map((h) => (
					<li key={h.host_id} className="card p-4 space-y-2">
						<div className="flex items-center justify-between gap-2">
							<HostLink row={h} />
							<FirewallBadge firewall={h.firewall} />
						</div>
						<ExposedBadge exposed={h.exposed} />
					</li>
				))}
			</ul>
		</div>
	);
};

const ExposureTab = ({
	section,
	onSection,
	kinds = FINDING_KINDS,
	allNames = true,
}) => {
	const active = kinds.some((k) => k.id === section) ? section : "port";
	const seg = useGlassSegmented([active]);
	const coverage = useVulnCoverage({ scope: "exposure" });
	const results = useQueries({
		queries: kinds.map((k) => ({
			queryKey: vulnKeys.findings(k.id),
			queryFn: () => vulnAPI.getFindings(k.id),
		})),
	});
	const hostsQ = useQuery({
		queryKey: vulnKeys.hosts,
		queryFn: vulnAPI.getHosts,
		enabled: active === "firewall",
	});
	const idx = kinds.findIndex((k) => k.id === active);
	const meta = kinds[idx];
	const current = results[idx];
	const rows = current.data || [];

	return (
		<div className="card p-4 sm:p-6 flex flex-col gap-4">
			<div
				ref={seg.ref}
				className="flex flex-wrap gap-2 glass-segmented"
				data-tone="soft"
			>
				{seg.indicator}
				{kinds.map((k, i) => {
					const Icon = k.icon;
					return (
						<Chip
							key={k.id}
							active={active === k.id}
							onClick={() => onSection(k.id)}
							count={results[i].data ? results[i].data.length : undefined}
						>
							<Icon className="h-3.5 w-3.5" aria-hidden="true" />
							{k.label}
						</Chip>
					);
				})}
			</div>
			{current.isLoading ? (
				<LoadingBlock className="h-40" />
			) : current.error && !current.data ? (
				<ErrorPanel error={current.error} onRetry={current.refetch} />
			) : rows.length === 0 ? (
				<EmptyState
					icon={ShieldCheck}
					title="Nothing to fix here"
					note={coverage}
				>
					{meta.empty}
				</EmptyState>
			) : (
				<FindingsList rows={rows} allNames={allNames} />
			)}
			{active === "firewall" && hostsQ.data && (
				<FirewallHosts hosts={hostsQ.data} findings={rows} />
			)}
		</div>
	);
};

export default ExposureTab;
