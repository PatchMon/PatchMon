import { useQueries } from "@tanstack/react-query";
import {
	EyeOff,
	Globe,
	Network,
	Shield,
	ShieldCheck,
	Users,
} from "lucide-react";
import { createContext, useContext } from "react";
import { Link } from "react-router-dom";
import { vulnAPI, vulnKeys } from "../../utils/vulnApi";
import {
	certLabel,
	certTone,
	daysUntil,
	exposureLevel,
	RISKY_USER_FLAGS,
	sortListening,
	USER_FLAG_LABELS,
	userFlags,
} from "../../utils/vulnerabilities";
import { useGlassSegmented } from "../glass/useGlassSegmented";
import TableShell from "../ui/TableShell";
import {
	Chip,
	EmptyState,
	ErrorPanel,
	LoadingBlock,
	RelativeTime,
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
} from "./shared";

export const EXPOSURE_SECTIONS = [
	{ id: "listening", label: "Listening ports", icon: Network },
	{ id: "firewall", label: "Firewall", icon: Shield },
	{ id: "user", label: "Users", icon: Users },
	{ id: "website", label: "Websites", icon: Globe },
	{ id: "unmanaged", label: "Blind spots", icon: EyeOff },
];

const flat = (f) => ({ ...f, ...(f?.data || {}) });

const HideHost = createContext(false);

const HostLink = ({ row }) =>
	useContext(HideHost) ? null : (
		<Link
			to={`/hosts/${row.host_id}?tab=vulnerabilities`}
			className="font-mono text-primary-700 dark:text-primary-300 hover:underline"
		>
			{row.hostname || row.host_id}
		</Link>
	);

const HostCell = ({ row }) =>
	useContext(HideHost) ? null : (
		<td className={TD_CLASS}>
			<HostLink row={row} />
		</td>
	);

const EXPOSURE_BADGE = {
	exposed_vulnerable: { label: "Exposed and vulnerable", cls: "badge-danger" },
	exposed: { label: "Exposed", cls: "badge-warning" },
	vulnerable: { label: "Local, vulnerable", cls: "badge-primary" },
	local: { label: "Local only", cls: "badge-secondary" },
};

const Table = ({ headers, children }) => {
	const hideHost = useContext(HideHost);
	return (
		<TableShell className="hidden md:block">
			<table className={TABLE_CLASS}>
				<thead className={THEAD_CLASS}>
					<tr>
						{headers
							.filter((h) => !hideHost || h !== "Host")
							.map((h) => (
								<th key={h} className={TH_CLASS}>
									{h}
								</th>
							))}
					</tr>
				</thead>
				<tbody className={TBODY_CLASS}>{children}</tbody>
			</table>
		</TableShell>
	);
};

const MobileList = ({ children }) => (
	<ul className="md:hidden space-y-3" data-glass-table>
		{children}
	</ul>
);

const ListeningSection = ({ rows }) => {
	const sorted = sortListening(rows);
	const hot = sorted.filter((r) => exposureLevel(r) === "exposed_vulnerable");
	return (
		<>
			{hot.length > 0 && (
				<p className="text-sm text-danger-700 dark:text-danger-300">
					{hot.length} {hot.length === 1 ? "port is" : "ports are"} reachable
					from outside and served by vulnerable software. Patch the package or
					close the port first.
				</p>
			)}
			<Table
				headers={[
					"Host",
					"Port",
					"Address",
					"Process",
					"Package",
					"Exposure",
					"CVEs",
				]}
			>
				{sorted.map((r) => {
					const level = exposureLevel(r);
					const b = EXPOSURE_BADGE[level];
					return (
						<tr
							key={`${r.host_id}-${r.proto}-${r.address}-${r.port}-${r.pid ?? r.process}`}
							className={
								level === "exposed_vulnerable"
									? "bg-danger-50 dark:bg-danger-900/20"
									: "row-hover"
							}
						>
							<HostCell row={r} />
							<td className={`${TD_CLASS} font-mono whitespace-nowrap`}>
								{r.port}/{r.proto}
							</td>
							<td className={`${TD_CLASS} font-mono text-xs`}>{r.address}</td>
							<td className={`${TD_CLASS} font-mono`}>{r.process || "-"}</td>
							<td className={`${TD_CLASS} font-mono text-xs`}>
								{r.package || "-"}
							</td>
							<td className={TD_CLASS}>
								<span className={`${b.cls} whitespace-nowrap`}>{b.label}</span>
							</td>
							<td className={`${TD_CLASS} tabular-nums`}>
								{r.cves || (r.vulnerable ? "Yes" : 0)}
							</td>
						</tr>
					);
				})}
			</Table>
			<MobileList>
				{sorted.map((r) => {
					const level = exposureLevel(r);
					const b = EXPOSURE_BADGE[level];
					return (
						<li
							key={`${r.host_id}-${r.proto}-${r.address}-${r.port}-${r.pid ?? r.process}`}
							className={`card p-4 space-y-2 ${level === "exposed_vulnerable" ? "ring-2 ring-danger-500" : ""}`}
						>
							<div className="flex items-center justify-between gap-2">
								<span className="font-mono text-base font-semibold text-secondary-900 dark:text-white">
									{r.port}/{r.proto}
								</span>
								<span className={b.cls}>{b.label}</span>
							</div>
							<p className="text-sm">
								<HostLink row={r} />{" "}
								<span className="font-mono text-secondary-500 dark:text-white/70">
									{r.address}
								</span>
							</p>
							<p className="text-sm font-mono text-secondary-600 dark:text-white/80">
								{r.process || "-"}
								{r.package ? ` (${r.package})` : ""}
							</p>
						</li>
					);
				})}
			</MobileList>
		</>
	);
};

const FirewallSection = ({ rows }) => (
	<>
		<Table headers={["Host", "Backend", "State", "Default inbound", "Rules"]}>
			{rows.map((r) => (
				<tr
					key={r.host_id}
					className={
						r.active ? "row-hover" : "bg-danger-50 dark:bg-danger-900/20"
					}
				>
					<HostCell row={r} />
					<td className={`${TD_CLASS} font-mono`}>{r.backend || "none"}</td>
					<td className={TD_CLASS}>
						{r.active ? (
							<span className="badge-success">Active</span>
						) : (
							<span className="badge-danger">Off</span>
						)}
					</td>
					<td className={TD_CLASS}>
						<span
							className={
								r.default_inbound === "deny"
									? "badge-success"
									: r.default_inbound === "allow"
										? "badge-danger"
										: "badge-secondary"
							}
						>
							{r.default_inbound || "unknown"}
						</span>
					</td>
					<td className={`${TD_CLASS} tabular-nums`}>
						{(r.rules || []).length}
					</td>
				</tr>
			))}
		</Table>
		<MobileList>
			{rows.map((r) => (
				<li
					key={r.host_id}
					className={`card p-4 space-y-2 ${r.active ? "" : "ring-2 ring-danger-500"}`}
				>
					<div className="flex items-center justify-between gap-2">
						<HostLink row={r} />
						{r.active ? (
							<span className="badge-success">Active</span>
						) : (
							<span className="badge-danger">Off</span>
						)}
					</div>
					<p className="text-sm text-secondary-600 dark:text-white/80">
						{r.backend || "No firewall"}, default inbound{" "}
						{r.default_inbound || "unknown"}, {(r.rules || []).length} rules
					</p>
				</li>
			))}
		</MobileList>
	</>
);

const FlagBadges = ({ user }) => (
	<div className="flex flex-wrap gap-1">
		{userFlags(user).map((f) => (
			<span
				key={f}
				className={RISKY_USER_FLAGS.has(f) ? "badge-danger" : "badge-warning"}
			>
				{USER_FLAG_LABELS[f] || f}
			</span>
		))}
		{user.sudo && <span className="badge-primary">Sudo</span>}
	</div>
);

const UsersSection = ({ rows }) => (
	<>
		<Table headers={["Host", "User", "UID", "Shell", "Findings", "Last login"]}>
			{rows.map((r) => (
				<tr key={`${r.host_id}-${r.name}`} className="row-hover">
					<HostCell row={r} />
					<td className={`${TD_CLASS} font-mono`}>{r.name}</td>
					<td className={`${TD_CLASS} font-mono tabular-nums`}>{r.uid}</td>
					<td className={`${TD_CLASS} font-mono text-xs`}>{r.shell}</td>
					<td className={TD_CLASS}>
						<FlagBadges user={r} />
					</td>
					<td className={`${TD_CLASS} whitespace-nowrap`}>
						<RelativeTime value={r.last_login} fallback="Never" />
					</td>
				</tr>
			))}
		</Table>
		<MobileList>
			{rows.map((r) => (
				<li key={`${r.host_id}-${r.name}`} className="card p-4 space-y-2">
					<div className="flex items-center justify-between gap-2">
						<span className="font-mono text-base font-semibold text-secondary-900 dark:text-white">
							{r.name}
						</span>
						<span className="text-xs text-secondary-500 dark:text-white/70">
							UID {r.uid}
						</span>
					</div>
					<HostLink row={r} />
					<FlagBadges user={r} />
					<p className="text-xs text-secondary-500 dark:text-white/70">
						Last login <RelativeTime value={r.last_login} fallback="never" />
					</p>
				</li>
			))}
		</MobileList>
	</>
);

const certDays = (r) => r.days_to_expiry ?? daysUntil(r.tls?.not_after);

const WebsitesSection = ({ rows }) => {
	const sorted = [...rows].sort(
		(a, b) => (certDays(a) ?? 1e9) - (certDays(b) ?? 1e9),
	);
	return (
		<>
			<Table
				headers={["Host", "Server", "Names", "Listen", "Certificate", "Issuer"]}
			>
				{sorted.map((r) => {
					const days = certDays(r);
					return (
						<tr
							key={`${r.host_id}-${r.config_file}-${(r.server_names || []).join(",")}-${(r.listen || []).join(",")}`}
							className="row-hover"
						>
							<HostCell row={r} />
							<td className={`${TD_CLASS} font-mono whitespace-nowrap`}>
								{r.server} {r.server_version}
							</td>
							<td
								className={`${TD_CLASS} font-mono text-xs [overflow-wrap:anywhere] max-w-xs`}
							>
								{(r.server_names || []).join(", ") || "-"}
							</td>
							<td className={`${TD_CLASS} font-mono text-xs`}>
								{(r.listen || []).join(", ")}
							</td>
							<td className={TD_CLASS}>
								{r.tls ? (
									<span className={`${certTone(days)} whitespace-nowrap`}>
										{certLabel(days)}
									</span>
								) : (
									<span className="badge-secondary">No TLS</span>
								)}
							</td>
							<td className={`${TD_CLASS} text-xs`}>{r.tls?.issuer || "-"}</td>
						</tr>
					);
				})}
			</Table>
			<MobileList>
				{sorted.map((r) => {
					const days = certDays(r);
					return (
						<li
							key={`${r.host_id}-${r.config_file}-${(r.server_names || []).join(",")}-${(r.listen || []).join(",")}`}
							className="card p-4 space-y-2"
						>
							<div className="flex items-center justify-between gap-2">
								<span className="font-mono text-sm font-semibold text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
									{(r.server_names || [])[0] || r.server}
								</span>
								{r.tls ? (
									<span className={certTone(days)}>{certLabel(days)}</span>
								) : (
									<span className="badge-secondary">No TLS</span>
								)}
							</div>
							<HostLink row={r} />
							<p className="text-xs font-mono text-secondary-500 dark:text-white/70">
								{r.server} {r.server_version}
							</p>
						</li>
					);
				})}
			</MobileList>
		</>
	);
};

const identity = (r) =>
	(r.purls || []).join(", ") ||
	r.cpe ||
	(r.version ? `version ${r.version}` : "Not identified");

const UnmanagedSection = ({ rows }) => (
	<>
		<p className="text-sm text-secondary-600 dark:text-white/80">
			Running software that no package manager owns, so patching cannot update
			it. Identified items are still checked against known CVEs.
		</p>
		<Table
			headers={["Host", "Path", "Process", "Kind", "Identified as", "CVEs"]}
		>
			{rows.map((r) => (
				<tr key={`${r.host_id}-${r.path}-${r.pid ?? ""}`} className="row-hover">
					<HostCell row={r} />
					<td
						className={`${TD_CLASS} font-mono text-xs [overflow-wrap:anywhere] max-w-xs`}
					>
						{r.path}
					</td>
					<td className={`${TD_CLASS} font-mono`}>
						{r.process || "-"}
						{r.user ? (
							<span className="text-xs text-secondary-500 dark:text-white/60">
								{" "}
								({r.user})
							</span>
						) : null}
					</td>
					<td className={TD_CLASS}>
						<span className="badge-secondary">{r.kind || "unknown"}</span>
					</td>
					<td
						className={`${TD_CLASS} font-mono text-xs [overflow-wrap:anywhere] max-w-xs`}
					>
						{identity(r)}
					</td>
					<td className={`${TD_CLASS} tabular-nums`}>
						{Number(r.cves) > 0 ? (
							<span className="font-semibold text-danger-600 dark:text-danger-400">
								{r.cves}
							</span>
						) : (
							0
						)}
					</td>
				</tr>
			))}
		</Table>
		<MobileList>
			{rows.map((r) => (
				<li
					key={`${r.host_id}-${r.path}-${r.pid ?? ""}`}
					className="card p-4 space-y-2"
				>
					<p className="font-mono text-sm font-semibold text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
						{r.path}
					</p>
					<HostLink row={r} />
					<p className="text-xs font-mono text-secondary-500 dark:text-white/70 [overflow-wrap:anywhere]">
						{identity(r)}
					</p>
				</li>
			))}
		</MobileList>
	</>
);

const SECTION_BODY = {
	listening: ListeningSection,
	firewall: FirewallSection,
	user: UsersSection,
	website: WebsitesSection,
	unmanaged: UnmanagedSection,
};

const EMPTY_TEXT = {
	listening: "No listening sockets were reported.",
	firewall: "No firewall data was reported.",
	user: "No risky accounts were found.",
	website: "No nginx or Apache sites were found.",
	unmanaged: "Every running binary belongs to a package.",
};

export const attentionCount = (id, rows) => {
	switch (id) {
		case "listening":
			return rows.filter((r) => exposureLevel(r) === "exposed_vulnerable")
				.length;
		case "firewall":
			return rows.filter((r) => !r.active).length;
		case "user":
			return rows.filter((r) =>
				userFlags(r).some((f) => RISKY_USER_FLAGS.has(f)),
			).length;
		case "website":
			return rows.filter((r) => {
				const d = certDays(r);
				return d !== null && d !== undefined && d <= 30;
			}).length;
		default:
			return rows.length;
	}
};

const ExposureTab = ({ section, onSection }) => {
	const active = EXPOSURE_SECTIONS.some((s) => s.id === section)
		? section
		: "listening";
	const seg = useGlassSegmented([active]);
	const results = useQueries({
		queries: EXPOSURE_SECTIONS.map((s) => ({
			queryKey: vulnKeys.findings(s.id),
			queryFn: () => vulnAPI.getFindings(s.id),
		})),
	});
	const idx = EXPOSURE_SECTIONS.findIndex((s) => s.id === active);
	const current = results[idx];
	const rows = (current.data || []).map(flat);
	const Body = SECTION_BODY[active];

	return (
		<div className="card p-4 sm:p-6 flex flex-col gap-4">
			<div
				ref={seg.ref}
				className="flex flex-wrap gap-2 glass-segmented"
				data-tone="soft"
			>
				{seg.indicator}
				{EXPOSURE_SECTIONS.map((s, i) => {
					const data = (results[i].data || []).map(flat);
					const n = results[i].data ? attentionCount(s.id, data) : undefined;
					const Icon = s.icon;
					return (
						<Chip
							key={s.id}
							active={active === s.id}
							onClick={() => onSection(s.id)}
							count={n}
						>
							<Icon className="h-3.5 w-3.5" aria-hidden="true" />
							{s.label}
						</Chip>
					);
				})}
			</div>
			{current.isLoading ? (
				<LoadingBlock className="h-40" />
			) : current.error ? (
				<ErrorPanel error={current.error} onRetry={current.refetch} />
			) : rows.length === 0 ? (
				<EmptyState icon={ShieldCheck} title="Nothing to show">
					{EMPTY_TEXT[active]}
				</EmptyState>
			) : (
				<Body rows={rows} />
			)}
		</div>
	);
};

export default ExposureTab;

export const HostExposureSection = ({ kind, rows }) => {
	const Body = SECTION_BODY[kind];
	if (!Body) return null;
	return (
		<HideHost.Provider value>
			<Body rows={(rows || []).map(flat)} />
		</HideHost.Provider>
	);
};
