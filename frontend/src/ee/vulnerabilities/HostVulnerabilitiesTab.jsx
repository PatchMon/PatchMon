import { useQuery } from "@tanstack/react-query";
import { CheckCircle, RefreshCw, ScanSearch } from "lucide-react";
import { useMemo, useRef, useState } from "react";
import LicenceLimitLink from "../../components/licence/LicenceLimitLink";
import LoadingBlock from "../../components/ui/LoadingBlock";
import { useAuth } from "../../contexts/AuthContext";
import { isProxmox } from "../../utils/proxmox";
import { hostVulnCoverageSentence } from "../../utils/securityCoverage";
import { clientVulnHost, hasFailedChecks } from "../msp/client/vulnScope";
import { useClientMode } from "../msp/useClientMode";
import { useInWorkspace } from "../msp/workspaces/useInWorkspace";
import { useWorkspacesOn } from "../msp/workspaces/useWorkspacesOn";
import ActionPanel from "./ActionPanel";
import { actionRows } from "./actionRows";
import CveDrawer from "./CveDrawer";
import HostVulnBoard from "./HostVulnBoard";
import { EmptyState, ErrorPanel } from "./shared";
import { useVulnActions } from "./useVulnActions";
import { useHostScan, useVulnScan } from "./useVulnScan";
import {
	isLimitReason,
	lastScanSummary,
	scanBlockText,
	vulnAPI,
	vulnKeys,
} from "./vulnApi";
import {
	cutListsNow,
	cveLimitText,
	hostLimitText,
	listCutText,
	missingSourcesText,
	movedText,
	notCheckedText,
	noVersionText,
	resultsFromText,
	severityRank,
	unsupportedText,
} from "./vulnUtils";

const ScanProgress = ({ text }) => (
	<span
		role="status"
		className="inline-flex items-center gap-2 text-primary-700 dark:text-primary-300"
	>
		<RefreshCw className="h-4 w-4 flex-shrink-0 animate-spin" />
		{text}
	</span>
);

const ScanBlockNote = ({ block, lastScan, workspacesOn }) => (
	<span id="scan-block" className="text-warning-700 dark:text-warning-300">
		{block.reason === "daily_limit" && lastScan ? `${lastScan} ` : ""}
		{scanBlockText(block, workspacesOn)}
		{isLimitReason(block.reason) && (
			<>
				{" "}
				<LicenceLimitLink />
			</>
		)}
	</span>
);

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

const NoCves = ({ view }) => {
	const host = view?.host || {};
	if (host.not_checked)
		return (
			<EmptyState icon={ScanSearch} title={notCheckedText(host)}>
				PatchMon could not look up all software on this host, so it does not
				know whether the host has CVEs.
			</EmptyState>
		);
	if (isIncomplete(view) || host.counts_incomplete)
		return (
			<EmptyState
				icon={ScanSearch}
				title="No CVEs found so far"
				note={hostVulnCoverageSentence(host)}
			>
				{isIncomplete(view)
					? "The last scan did not check everything on this host, so CVEs can be missing here."
					: hostLimitText(host)}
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
	const inWorkspace = useInWorkspace();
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
	const scope = { host_id: hostId };
	const actionsQ = useQuery({
		queryKey: vulnKeys.scopedActions(scope),
		queryFn: () => vulnAPI.getActions(scope),
		enabled: !clientMode,
	});

	const scan = useVulnScan();
	const { block, showsBlock, progress, problem, ...state } = useHostScan(
		hostId,
		data,
		{ canScan, clientMode, provider: clientMode || inWorkspace },
	);

	const host = data?.host || {};
	const name = host.hostname || hostName || hostId;
	const vulns = useMemo(() => sortVulns(data?.vulnerabilities || []), [data]);
	const rows = useMemo(() => actionRows(actionsQ.data), [actionsQ.data]);

	if (isLoading) return <LoadingBlock />;
	const missing = error?.response?.status === 404;
	if (error && !missing && vulns.length === 0) {
		return <ErrorPanel error={error} onRetry={refetch} />;
	}

	if (block?.reason === "unsupported_os") {
		return (
			<div className="card">
				<EmptyState icon={ScanSearch} title={unsupportedText(host.os)}>
					Only Linux and macOS hosts are scanned. Turning CVE scanning on for
					this host has no effect.
				</EmptyState>
			</div>
		);
	}

	const blockNote = showsBlock && (
		<ScanBlockNote
			block={block}
			lastScan={lastScanSummary(state.lastScan)}
			workspacesOn={workspacesOn}
		/>
	);
	const describedBy = showsBlock ? "scan-block" : undefined;

	if (missing || data?.host?.scanned === false) {
		return (
			<div className="card">
				<div className="px-4 pt-4 sm:px-6 empty:hidden">
					<KernelNote os={host.os} />
				</div>
				<EmptyState
					icon={ScanSearch}
					title={
						host.not_checked || problem
							? notCheckedText(host)
							: "This host has not been scanned yet"
					}
					action={
						canScan ? (
							<button
								type="button"
								onClick={() => scan.run({ host_ids: [hostId] })}
								disabled={scan.isPending || state.disabled}
								aria-describedby={describedBy}
								className="btn-primary inline-flex items-center gap-2 min-h-[44px] disabled:opacity-50"
							>
								<ScanSearch className="h-4 w-4" />
								{state.again ? "Scan again" : "Scan this host now"}
							</button>
						) : null
					}
				>
					{host.cve_limit ? (
						cveLimitText(host.cve_limit)
					) : progress ? (
						<ScanProgress text={progress} />
					) : problem ? (
						problem
					) : state.noCoverage ? (
						state.noCoverage
					) : showsBlock ? null : clientMode ? (
						"Results show here after its first scan. Ask your provider if you expected one."
					) : (
						"The agent sends an inventory once a day. Results show here after the first scan."
					)}
					{blockNote && <span className="mt-2 block">{blockNote}</span>}
				</EmptyState>
			</div>
		);
	}

	const earlier = vulns.length > 0 && resultsFromText(host);
	const lastScanNote = [state.lastScanText, earlier && `${earlier}.`]
		.filter(Boolean)
		.join(" ");
	const cutText = listCutText(cutListsNow(host, vulns));
	const notes = [
		progress && { key: "progress", text: <ScanProgress text={progress} /> },
		blockNote && { key: "block", warning: true, text: blockNote },
		host.cve_limit && {
			key: "cve-limit",
			warning: true,
			text: cveLimitText(host.cve_limit, {
				resultsFrom: host.not_checked ? null : host.last_scan_at,
			}),
		},
		lastScanNote && { key: "last-scan", warning: true, text: lastScanNote },
		state.stoppedText && { key: "stopped", text: state.stoppedText },
		missingSourcesText(state.lastScan) && {
			key: "sources",
			text: missingSourcesText(state.lastScan),
		},
		movedText(host) && { key: "moved", text: movedText(host) },
		cutText && {
			key: "list-cut",
			text: cutText,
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
						disabled: scan.isPending || state.disabled,
						describedBy,
						label: state.again ? "Scan again" : "Scan now",
					}
				}
				onRefresh={() => {
					refetch();
					state.resume();
				}}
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
					scope={scope}
				/>
			)}
			<CveDrawer
				key={cveId || "none"}
				cveId={cveId}
				onClose={() => setCveId(null)}
				scope={scope}
				canManage={canManage}
				showAdvisory={!clientMode}
				canPatch={todo.canPatch}
				patching={todo.patching}
				onPatch={(id) =>
					todo.patchCve(id, {
						scope,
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
