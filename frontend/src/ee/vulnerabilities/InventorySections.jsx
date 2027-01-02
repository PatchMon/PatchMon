import { EyeOff, Globe, Network, Shield, Users } from "lucide-react";
import TableShell from "../../components/ui/TableShell";
import {
	RelativeTime,
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
} from "./shared";
import {
	atLeast,
	certLabel,
	certTone,
	daysUntil,
	exposureLevel,
	RISKY_USER_FLAGS,
	sortListening,
	USER_FLAG_LABELS,
	userFlags,
} from "./vulnUtils";

export const INVENTORY_SECTIONS = [
	{ id: "listening", label: "Listening ports", icon: Network },
	{ id: "firewall", label: "Firewall", icon: Shield },
	{ id: "users", label: "Users", icon: Users },
	{ id: "websites", label: "Websites", icon: Globe },
	{ id: "unmanaged", label: "Blind spots", icon: EyeOff },
];

const EXPOSURE_BADGE = {
	exposed_vulnerable: { label: "Exposed and vulnerable", cls: "badge-danger" },
	exposed: { label: "Exposed", cls: "badge-warning" },
	vulnerable: { label: "Local, vulnerable", cls: "badge-primary" },
	local: { label: "Local only", cls: "badge-secondary" },
};

const Table = ({ headers, children }) => (
	<TableShell className="hidden md:block">
		<table className={TABLE_CLASS}>
			<thead className={THEAD_CLASS}>
				<tr>
					{headers.map((h) => (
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

const MobileList = ({ children }) => (
	<ul className="md:hidden space-y-3" data-glass-table>
		{children}
	</ul>
);

const listenKey = (r) =>
	`${r.proto}-${r.address}-${r.port}-${r.pid ?? r.process ?? ""}`;

const Listening = ({ rows }) => {
	const sorted = sortListening(rows);
	const hot = sorted.filter((r) => exposureLevel(r) === "exposed_vulnerable");
	return (
		<>
			{hot.length > 0 && (
				<p className="text-sm text-danger-700 dark:text-danger-300">
					{hot.length} {hot.length === 1 ? "port is" : "ports are"} reachable
					from other machines and served by vulnerable software. Patch the
					package or close the port first.
				</p>
			)}
			<Table
				headers={["Port", "Address", "Process", "Package", "Exposure", "CVEs"]}
			>
				{sorted.map((r) => {
					const level = exposureLevel(r);
					const b = EXPOSURE_BADGE[level];
					return (
						<tr
							key={listenKey(r)}
							className={
								level === "exposed_vulnerable"
									? "bg-danger-50 dark:bg-danger-900/20"
									: "row-hover"
							}
						>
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
								{atLeast(r.cves, r.cves_incomplete)}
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
							key={listenKey(r)}
							className={`card p-4 space-y-2 ${level === "exposed_vulnerable" ? "ring-2 ring-danger-500" : ""}`}
						>
							<div className="flex items-center justify-between gap-2">
								<span className="font-mono text-base font-semibold text-secondary-900 dark:text-white">
									{r.port}/{r.proto}
								</span>
								<span className={b.cls}>{b.label}</span>
							</div>
							<p className="text-sm font-mono text-secondary-600 dark:text-white/80 [overflow-wrap:anywhere]">
								{r.address} {r.process || ""}
								{r.package ? ` (${r.package})` : ""}
							</p>
						</li>
					);
				})}
			</MobileList>
		</>
	);
};

const Firewall = ({ rows }) => {
	const fw = rows[0] || {};
	const rules = fw.rules || [];
	return (
		<div className="space-y-3">
			<div className="flex flex-wrap items-center gap-2 text-sm text-secondary-700 dark:text-white/90">
				<span className="font-mono">{fw.backend || "none"}</span>
				{fw.active ? (
					<span className="badge-success">Active</span>
				) : (
					<span className="badge-danger">Off</span>
				)}
				<span>
					Default inbound{" "}
					<span
						className={
							fw.default_inbound === "deny"
								? "badge-success"
								: fw.default_inbound === "allow"
									? "badge-danger"
									: "badge-secondary"
						}
					>
						{fw.default_inbound || "unknown"}
					</span>
				</span>
			</div>
			{rules.length > 0 && (
				<>
					<Table headers={["Port", "Action", "Source", "Rule"]}>
						{rules.map((r) => (
							<tr
								key={`${r.raw}-${r.port}-${r.action}-${r.source}`}
								className="row-hover"
							>
								<td className={`${TD_CLASS} font-mono`}>{r.port || "any"}</td>
								<td className={TD_CLASS}>
									<span
										className={
											r.action === "allow" ? "badge-warning" : "badge-secondary"
										}
									>
										{r.action || "-"}
									</span>
								</td>
								<td className={`${TD_CLASS} font-mono text-xs`}>
									{r.source || "any"}
								</td>
								<td
									className={`${TD_CLASS} font-mono text-xs [overflow-wrap:anywhere] max-w-md`}
								>
									{r.raw}
								</td>
							</tr>
						))}
					</Table>
					<MobileList>
						{rules.map((r) => (
							<li
								key={`${r.raw}-${r.port}-${r.action}-${r.source}`}
								className="card p-3 space-y-1"
							>
								<p className="text-sm">
									<span className="font-mono">{r.port || "any"}</span>{" "}
									{r.action} from {r.source || "any"}
								</p>
								<p className="font-mono text-xs text-secondary-500 dark:text-white/70 [overflow-wrap:anywhere]">
									{r.raw}
								</p>
							</li>
						))}
					</MobileList>
				</>
			)}
		</div>
	);
};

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
		{(user.finding_titles || []).map((t) => (
			<span key={t} className="badge-warning">
				{t}
			</span>
		))}
		{user.sudo && <span className="badge-primary">Sudo</span>}
		{user.has_authorized_keys && (
			<span className="badge-secondary">SSH keys</span>
		)}
	</div>
);

const UsersList = ({ rows }) => (
	<>
		<Table
			headers={["User", "UID", "Shell", "Password", "Notes", "Last login"]}
		>
			{rows.map((r) => (
				<tr key={r.name} className="row-hover">
					<td className={`${TD_CLASS} font-mono`}>{r.name}</td>
					<td className={`${TD_CLASS} font-mono tabular-nums`}>{r.uid}</td>
					<td className={`${TD_CLASS} font-mono text-xs`}>{r.shell}</td>
					<td className={TD_CLASS}>
						<span
							className={
								r.password === "empty" ? "badge-danger" : "badge-secondary"
							}
						>
							{r.password || "-"}
						</span>
					</td>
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
				<li key={r.name} className="card p-4 space-y-2">
					<div className="flex items-center justify-between gap-2">
						<span className="font-mono text-base font-semibold text-secondary-900 dark:text-white">
							{r.name}
						</span>
						<span className="text-xs text-secondary-500 dark:text-white/70">
							UID {r.uid}
						</span>
					</div>
					<FlagBadges user={r} />
					<p className="text-xs text-secondary-500 dark:text-white/70">
						Last login <RelativeTime value={r.last_login} fallback="never" />
					</p>
				</li>
			))}
		</MobileList>
	</>
);

export const certDays = (r) =>
	r.days_to_expiry ?? r.days_left ?? daysUntil(r.tls?.not_after ?? r.not_after);

const siteKey = (r) =>
	`${r.config_file}-${(r.server_names || []).join(",")}-${(r.listen || []).join(",")}`;

const Websites = ({ rows }) => {
	const sorted = [...rows].sort(
		(a, b) => (certDays(a) ?? 1e9) - (certDays(b) ?? 1e9),
	);
	return (
		<>
			<Table headers={["Server", "Names", "Listen", "Certificate", "Issuer"]}>
				{sorted.map((r) => {
					const days = certDays(r);
					return (
						<tr key={siteKey(r)} className="row-hover">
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
						<li key={siteKey(r)} className="card p-4 space-y-2">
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

export const unmanagedIdentity = (r) => {
	const purls = (r.purls || []).filter(
		(p) => !p.startsWith("pkg:golang/stdlib"),
	);
	if (purls.length) {
		const shown = purls.slice(0, 2).join(", ");
		return purls.length > 2 ? `${shown} and ${purls.length - 2} more` : shown;
	}
	return r.cpe || (r.version ? `version ${r.version}` : "Not identified");
};

const Unmanaged = ({ rows }) => (
	<>
		<p className="text-sm text-secondary-600 dark:text-white/80">
			Running software that no package manager owns, so patching cannot update
			it. Identified items are still checked against known CVEs. PatchMon agents
			this server knows are not listed.
		</p>
		<Table headers={["Path", "Process", "Kind", "Identified as", "CVEs"]}>
			{rows.map((r) => (
				<tr key={`${r.path}-${r.pid ?? ""}`} className="row-hover">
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
						{unmanagedIdentity(r)}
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
				<li key={`${r.path}-${r.pid ?? ""}`} className="card p-4 space-y-2">
					<p className="font-mono text-sm font-semibold text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
						{r.path}
					</p>
					<p className="text-xs font-mono text-secondary-500 dark:text-white/70 [overflow-wrap:anywhere]">
						{unmanagedIdentity(r)}
					</p>
				</li>
			))}
		</MobileList>
	</>
);

const BODIES = {
	listening: Listening,
	firewall: Firewall,
	users: UsersList,
	websites: Websites,
	unmanaged: Unmanaged,
};

export const InventorySection = ({ kind, rows }) => {
	const Body = BODIES[kind];
	return Body ? <Body rows={rows || []} /> : null;
};
