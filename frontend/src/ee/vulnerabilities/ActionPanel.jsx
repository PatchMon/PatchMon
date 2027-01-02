import { ArrowUpRight, Power, Wrench } from "lucide-react";
import { Link } from "react-router-dom";
import { PanelCves, PanelHosts, PanelTitle, useInstalls } from "./panelParts";
import SidePanel from "./SidePanel";
import {
	EarlierText,
	ErrorPanel,
	KevBadge,
	SeverityBadge,
	StatusBadge,
} from "./shared";

const HOW = {
	update_agent: [
		"Update the agent on these hosts, or turn on automatic agent updates for them.",
		"Scan the hosts again to check the result.",
	],
	enable_firewall: [
		"Allow SSH and the ports your services need first, so you do not lock yourself out.",
		"Turn on the host's firewall, for example ufw on Ubuntu and Debian or firewalld on Rocky, Alma and Fedora.",
		"Scan the host again to check the result.",
	],
	close_port: [
		"If nothing needs the program, stop and disable its service.",
		"If only this host needs it, let it listen on 127.0.0.1.",
		"If other machines need it, allow only their addresses in the firewall.",
	],
	lock_user: [
		"Ask who uses the account before you change it.",
		"Lock it with usermod -L, or remove it if nobody needs it.",
	],
	investigate_unmanaged: [
		"Find out who installed the program and whether it is still needed.",
		"If it is needed, update or rebuild it, because package updates never reach it.",
		"If it is not, stop it and remove it.",
	],
};

const plural = (n, one, many) =>
	`${n.toLocaleString("en-GB")} ${n === 1 ? one : many}`;

const offerText = (row, installs) => {
	if (row.fix !== "fixable" || row.hosts.length !== 1) return null;
	const mine = (installs ?? []).filter(
		(i) => i.host_id === row.hosts[0].id && i.candidate_version,
	);
	const versions = new Set(
		mine.map((i) => `${i.installed_version}\n${i.candidate_version}`),
	);
	if (versions.size !== 1) return null;
	const [installed, offered] = [...versions][0].split("\n");
	return `Installed ${installed}. Your repositories offer ${offered}, which fixes ${plural(row.cves, "CVE", "CVEs")}.`;
};

const ActionPanel = ({
	row,
	onClose,
	canPatch,
	canReboot,
	patching,
	onPatch,
	onReboot,
	onOpenCve,
	onViewCves,
	scope,
}) => {
	const byPackage =
		row.fix && !row.isKernel && !["reboot", "update_agent"].includes(row.kind);
	const installs = useInstalls(byPackage ? row.name : null);
	const steps = HOW[row.kind];
	const showWindow = row.canPatch && canPatch;

	return (
		<SidePanel
			title={row.title}
			closeLabel="Close action details"
			onClose={onClose}
			badges={
				<>
					<SeverityBadge severity={row.severity} />
					{row.fix && <StatusBadge status={row.fix} />}
					<KevBadge kev={row.kev > 0} />
				</>
			}
		>
			<p className="text-sm text-secondary-700 dark:text-white/90 [overflow-wrap:anywhere]">
				{offerText(row, installs.data) ?? row.action.why}
			</p>
			<EarlierText row={row.action} />

			<div className="flex flex-wrap gap-2 empty:hidden">
				{row.canPatch && canPatch && (
					<button
						type="button"
						onClick={() => onPatch(row)}
						disabled={patching}
						className="btn-primary gap-2 min-h-[44px] sm:min-h-[36px] disabled:opacity-50 disabled:cursor-not-allowed"
					>
						<Wrench className="h-4 w-4" />
						Patch {row.isKernel ? "the kernel" : row.name} on{" "}
						{plural(row.hosts.length, "host", "hosts")}
					</button>
				)}
				{row.kind === "reboot" && canReboot && (
					<button
						type="button"
						onClick={() => onReboot(row)}
						className="btn-primary gap-2 min-h-[44px] sm:min-h-[36px]"
					>
						<Power className="h-4 w-4" />
						Reboot {plural(row.hosts.length, "host", "hosts")}
					</button>
				)}
				{row.hosts.length === 1 && (
					<Link
						to={`/hosts/${row.hosts[0].id}?tab=vulnerabilities`}
						className="btn-outline gap-2 min-h-[44px] sm:min-h-[36px]"
					>
						Open host
						<ArrowUpRight className="h-4 w-4" />
					</Link>
				)}
			</div>

			{steps && (
				<section>
					<PanelTitle>What to do</PanelTitle>
					<ol className="list-decimal pl-5 space-y-1 text-sm text-secondary-700 dark:text-white/90">
						{steps.map((s) => (
							<li key={s}>{s}</li>
						))}
					</ol>
				</section>
			)}

			{row.cveIds.length > 0 && (
				<PanelCves
					key={row.id}
					title={row.fix === "fixable" ? "CVEs fixed by this" : "CVEs"}
					query={{ ids: row.cveIds, ...scope }}
					total={Number(row.action.impact?.cves) || row.cveIds.length}
					onOpenCve={onOpenCve}
					onViewAll={byPackage ? () => onViewCves(row.name) : undefined}
				/>
			)}

			{installs.error && (
				<ErrorPanel
					error={installs.error}
					onRetry={installs.refetch}
					title="Could not load the installed versions"
				/>
			)}
			<PanelHosts
				key={`hosts-${row.id}`}
				hosts={row.hosts}
				installs={byPackage ? installs.data : undefined}
				showWindow={showWindow}
			/>
		</SidePanel>
	);
};

export default ActionPanel;
