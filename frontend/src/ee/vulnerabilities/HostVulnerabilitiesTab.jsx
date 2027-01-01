import { useQuery } from "@tanstack/react-query";
import { CheckCircle, ScanSearch } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import LicenceLimitLink from "../../components/licence/LicenceLimitLink";
import LoadingBlock from "../../components/ui/LoadingBlock";
import { useAuth } from "../../contexts/AuthContext";
import { vulnActionsQuery } from "../../queries/pageQueries";
import { isProxmox } from "../../utils/proxmox";
import { hostVulnCoverageSentence } from "../../utils/securityCoverage";
import { clientVulnHost, hasFailedChecks } from "../msp/client/vulnScope";
import { useClientMode } from "../msp/useClientMode";
import { useWorkspacesOn } from "../msp/workspaces/useWorkspacesOn";
import ActionPanel from "./ActionPanel";
import { actionRows, onHosts } from "./actionRows";
import CveDrawer from "./CveDrawer";
import HostVulnBoard from "./HostVulnBoard";
import { EmptyState, ErrorPanel } from "./shared";
import { useVulnActions } from "./useVulnActions";
import { useVulnScan } from "./useVulnScan";
import { limitReasonText, vulnAPI, vulnKeys } from "./vulnApi";
import { cveLimitText, noVersionText, severityRank } from "./vulnUtils";

const showsLastScan = (scan) =>
	["partial", "failed"].includes(scan?.status) &&
	(scan.reason !== "cve_limit" || Boolean(scan.error));

const isIncomplete = (view) =>
	["partial", "failed"].includes(view?.last_scan?.status) ||
	Boolean(view?.host?.cve_limit?.incomplete);

const sortVulns = (rows) =>
	[...rows].sort(
		(a, b) =>
			(b.kev ? 1 : 0) - (a.kev ? 1 : 0) ||
			severityRank(b.severity) - severityRank(a.severity) ||
			(Number(b.epss) || 0) - (Number(a.epss) || 0),
	);

const failedChecks = (view, clientMode) => {
	if (!hasFailedChecks(view)) return null;
	if (clientMode)
		return "Some checks could not run on this host, so this section may be incomplete.";
	return `Some checks could not run on this host: ${view.collector_errors
		.map((e) => `${e.collector} (${e.error})`)
		.join("; ")}`;
};

const KERNEL_NOTE = "The Proxmox kernel is not checked for CVEs yet.";

const KernelNote = ({ os }) =>
	isProxmox(os) ? (
		<p className="text-sm text-secondary-600 dark:text-white/80">
			{KERNEL_NOTE}
		</p>
	) : null;

export const cvesOnHost = (row, vulns) => {
	if (row.cves === null || !row.name || row.isKernel) return row.cves;
	const known = row.cveIds.length >= row.cves ? new Set(row.cveIds) : null;
	const ids = new Set(
		vulns
			.filter(
				(v) =>
					(known ? known.has(v.cve_id) : v.status === row.fix) &&
					(v.source_package === row.name || v.package === row.name),
			)
			.map((v) => v.cve_id),
	);
	return ids.size || row.cves;
};

const NoCves = ({ view }) => {
	const host = view?.host || {};
	if (host.not_checked)
		return (
			<EmptyState icon={ScanSearch} title="Not checked yet">
				PatchMon could not look up all software on this host, so it does not
				know whether the host has CVEs.
			</EmptyState>
		);
	if (isIncomplete(view))
		return (
			<EmptyState
				icon={ScanSearch}
				title="No CVEs found so far"
				note={hostVulnCoverageSentence(host)}
			>
				The last scan did not check everything on this host, so CVEs can be
				missing here.
			</EmptyState>
		);
	return (
		<EmptyState
			icon={CheckCircle}
			title="No known vulnerabilities"
			note={hostVulnCoverageSentence(host)}
		>
			No installed package on this host matches a known CVE.
		</EmptyState>
	);
};

const HostVulnerabilitiesTab = ({ hostId, hostName }) => {
	const { canManageHosts, entitlements } = useAuth();
	const workspacesOn = useWorkspacesOn();
	const canManage = canManageHosts();
	const clientMode = useClientMode();
	const canScan = canManage && entitlements?.modules?.pmvas !== "read_only";
	const [cveId, setCveId] = useState(null);
	const openCveId = useRef(cveId);
	openCveId.current = cveId;
	const todo = useVulnActions();
	const [actionId, setActionId] = useState(null);

	const { data, isLoading, error, refetch, isFetching } = useQuery({
		queryKey: vulnKeys.host(hostId),
		queryFn: () => vulnAPI.getHost(hostId),
		enabled: Boolean(hostId),
		select: clientMode ? clientVulnHost : undefined,
	});
	const actionsQ = useQuery({ ...vulnActionsQuery, enabled: !clientMode });

	const scan = useVulnScan();

	const host = data?.host || {};
	const name = host.hostname || hostName || hostId;
	const vulns = useMemo(() => sortVulns(data?.vulnerabilities || []), [data]);
	const rows = useMemo(
		() =>
			onHosts(actionRows(actionsQ.data), new Set([hostId])).map((r) => ({
				...r,
				cves: cvesOnHost(r, vulns),
			})),
		[actionsQ.data, hostId, vulns],
	);

	if (isLoading) return <LoadingBlock />;
	const missing = error?.response?.status === 404;
	if (error && !missing && !data) {
		return <ErrorPanel error={error} onRetry={refetch} />;
	}

	if (missing || data?.host?.scanned === false) {
		return (
			<div className="card">
				<div className="px-4 pt-4 sm:px-6 empty:hidden">
					<KernelNote os={host.os} />
				</div>
				<EmptyState
					icon={ScanSearch}
					title={
						host.not_checked
							? "Not checked yet"
							: "This host has not been scanned yet"
					}
					action={
						canScan ? (
							<button
								type="button"
								onClick={() => scan.run({ host_ids: [hostId] })}
								disabled={scan.isPending}
								className="btn-primary inline-flex items-center gap-2 min-h-[44px] disabled:opacity-50"
							>
								<ScanSearch className="h-4 w-4" />
								Scan this host now
							</button>
						) : null
					}
				>
					{host.cve_limit ? (
						cveLimitText(host.cve_limit)
					) : data?.host?.limit_reason ? (
						<>
							Not scanned.{" "}
							{limitReasonText(
								data.host.limit_reason,
								data.host.limit_value,
								workspacesOn,
							)}{" "}
							<LicenceLimitLink />
						</>
					) : clientMode ? (
						"Results show here after its first scan. Ask your provider if you expected one."
					) : (
						"The agent sends an inventory once a day. Results show here after the first scan."
					)}
				</EmptyState>
			</div>
		);
	}

	const limitNote = host.limit_reason
		? limitReasonText(host.limit_reason, host.limit_value, workspacesOn)
		: null;
	const notes = [
		limitNote && {
			key: "limit",
			warning: true,
			text: (
				<span id="scan-block">
					{limitNote} <LicenceLimitLink />
				</span>
			),
		},
		host.cve_limit && {
			key: "cve-limit",
			warning: true,
			text: cveLimitText(host.cve_limit, {
				resultsFrom: host.not_checked ? null : host.last_scan_at,
			}),
		},
		showsLastScan(data?.last_scan) && {
			key: "last-scan",
			warning: true,
			text: `${
				data.last_scan.status === "partial"
					? "The last scan is incomplete"
					: "The last scan did not finish, so this list can be out of date"
			}${data.last_scan.error ? `: ${data.last_scan.error}` : ""}.`,
		},
		failedChecks(data, clientMode) && {
			key: "checks",
			warning: true,
			text: failedChecks(data, clientMode),
		},
		isProxmox(host.os) && { key: "kernel", text: KERNEL_NOTE },
		noVersionText(data?.no_version) && {
			key: "no-version",
			text: noVersionText(data.no_version),
		},
	].filter(Boolean);

	const openRow = rows.find((r) => r.id === actionId);

	return (
		<>
			<HostVulnBoard
				hostId={hostId}
				view={data}
				name={name}
				vulns={vulns}
				actions={actionsQ.data && rows}
				actionsQuery={actionsQ}
				todo={todo}
				clientMode={clientMode}
				notes={notes}
				scan={
					canScan && {
						run: () => scan.run({ host_ids: [hostId] }),
						disabled: scan.isPending,
						describedBy: limitNote ? "scan-block" : undefined,
						label: "Scan now",
					}
				}
				onRefresh={refetch}
				refreshing={isFetching}
				cveId={cveId}
				onOpenCve={setCveId}
				onOpenAction={setActionId}
				emptyCves={<NoCves view={data} />}
			/>
			{openRow && (
				<ActionPanel
					row={openRow}
					onClose={() => setActionId(null)}
					canPatch={todo.canPatch}
					canReboot={todo.canReboot}
					patching={todo.patching}
					onPatch={(r) => {
						setActionId(null);
						todo.patch([r]);
					}}
					onReboot={(r) => {
						setActionId(null);
						todo.reboot(r);
					}}
					onOpenCve={setCveId}
				/>
			)}
			<CveDrawer
				key={cveId || "none"}
				cveId={cveId}
				onClose={() => setCveId(null)}
				canManage={canManage}
				showAdvisory={!clientMode}
				canPatch={todo.canPatch}
				patching={todo.patching}
				onPatch={(id) =>
					todo.patchCve(id, {
						hostId,
						isWanted: () => openCveId.current === id,
						onReady: () => setCveId(null),
					})
				}
			/>
			{todo.dialogs}
		</>
	);
};

export default HostVulnerabilitiesTab;
