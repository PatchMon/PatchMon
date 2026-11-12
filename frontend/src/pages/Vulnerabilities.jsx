import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
	BarChart3,
	Bug,
	Gauge,
	History,
	ListTodo,
	Network,
	Package,
	RefreshCw,
	ScanSearch,
	Server,
	ShieldAlert,
	Siren,
	Wrench,
} from "lucide-react";
import { useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import CountUp from "../components/glass/CountUp";
import PageHeader, {
	HeaderIconButton,
	HeaderTabs,
} from "../components/layout/PageHeader";
import PageStats from "../components/layout/PageStats";
import ModuleGate from "../components/ModuleGate";
import StatPill from "../components/ui/StatPill";
import Tooltip from "../components/ui/Tooltip";
import ActionsTab from "../components/vulnerabilities/ActionsTab";
import CveDrawer from "../components/vulnerabilities/CveDrawer";
import CvesTab from "../components/vulnerabilities/CvesTab";
import ExposureTab from "../components/vulnerabilities/ExposureTab";
import HostsTab from "../components/vulnerabilities/HostsTab";
import OverviewTab from "../components/vulnerabilities/OverviewTab";
import PackagesTab from "../components/vulnerabilities/PackagesTab";
import PatchActionWizard from "../components/vulnerabilities/PatchActionWizard";
import ScansTab from "../components/vulnerabilities/ScansTab";
import {
	EmptyState,
	ErrorPanel,
	LoadingBlock,
} from "../components/vulnerabilities/shared";
import { useVulnScan } from "../components/vulnerabilities/useVulnScan";
import { useAuth } from "../contexts/AuthContext";
import { useTabParam } from "../hooks/useTabParam";
import { vulnActionsQuery, vulnSummaryQuery } from "../queries/pageQueries";
import { invalidateVulnData } from "../utils/vulnApi";
import { riskMeta } from "../utils/vulnerabilities";

export const VULN_TABS = [
	{ id: "overview", label: "Overview", icon: BarChart3 },
	{ id: "actions", label: "Actions", icon: ListTodo },
	{ id: "cves", label: "CVEs", icon: Bug },
	{ id: "packages", label: "Packages", icon: Package },
	{ id: "hosts", label: "Hosts", icon: Server },
	{ id: "exposure", label: "Exposure", icon: Network },
	{ id: "scans", label: "Scans", icon: History },
];

const TAB_IDS = new Set(VULN_TABS.map((t) => t.id));

const VulnerabilitiesPage = () => {
	const queryClient = useQueryClient();
	const { canManageHosts, entitlements } = useAuth();
	const canManage = canManageHosts();
	const readOnly = entitlements?.modules?.pmvas === "read_only";
	const canScan = canManage && !readOnly;
	const [sp, setSp] = useSearchParams();
	const urlTab = sp.get("tab");
	const activeTab = TAB_IDS.has(urlTab) ? urlTab : "overview";
	useTabParam(activeTab);
	const [patchTarget, setPatchTarget] = useState(null);

	const summaryQ = useQuery(vulnSummaryQuery);
	const actionsQ = useQuery(vulnActionsQuery);
	const summary = summaryQ.data;
	const totals = summary?.totals || {};

	const goTo = (tab, params = {}) =>
		setSp(() => {
			const next = new URLSearchParams();
			next.set("tab", tab);
			for (const [k, v] of Object.entries(params)) {
				if (v !== undefined && v !== null && v !== "" && v !== "all")
					next.set(k, String(v));
			}
			return next;
		});

	const setParam = (key, value) =>
		setSp(
			(prev) => {
				const next = new URLSearchParams(prev);
				if (!value || value === "all") next.delete(key);
				else next.set(key, value);
				return next;
			},
			{ replace: true },
		);

	const openCve = (id) => setParam("cve", id);
	const closeCve = () => setParam("cve", null);
	const cveId = sp.get("cve");

	const scan = useVulnScan();
	const runScan = scan.run;

	const refreshAll = () => invalidateVulnData(queryClient);
	const fetching = summaryQ.isFetching || actionsQ.isFetching;

	const hostName = useMemo(() => {
		const id = sp.get("host_id");
		if (!id) return null;
		return (
			(summary?.severity_by_host || []).find((h) => h.host_id === id)
				?.hostname || null
		);
	}, [sp, summary]);

	const tabs = VULN_TABS.map((t) =>
		t.id === "actions" && actionsQ.data?.length
			? { ...t, badge: actionsQ.data.length }
			: t,
	);

	const scanButton = canManage ? (
		readOnly ? (
			<Tooltip
				content="Your licence for vulnerability scanning is read-only"
				side="bottom"
			>
				<span className="inline-flex">
					<button
						type="button"
						disabled
						className="btn-primary flex items-center gap-2 min-h-[44px] md:min-h-0 pointer-events-none disabled:opacity-50"
					>
						<ScanSearch className="h-4 w-4" />
						<span className="hidden md:inline">Scan now</span>
					</button>
				</span>
			</Tooltip>
		) : (
			<button
				type="button"
				onClick={() => runScan({ all: true })}
				disabled={scan.isPending}
				aria-label="Scan all hosts now"
				className="btn-primary flex items-center gap-2 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
			>
				{scan.isPending ? (
					<RefreshCw className="h-4 w-4 animate-spin" />
				) : (
					<ScanSearch className="h-4 w-4" />
				)}
				<span className="hidden md:inline">Scan now</span>
			</button>
		)
	) : null;

	const header = (
		<PageHeader
			tabs={
				<HeaderTabs
					tabs={tabs}
					active={activeTab}
					onChange={(id) => goTo(id)}
					label="Vulnerability sections"
				/>
			}
			actions={
				<>
					<HeaderIconButton
						icon={RefreshCw}
						label="Refresh vulnerability data"
						onClick={refreshAll}
						disabled={fetching}
						spinning={fetching}
					/>
					{scanButton}
				</>
			}
		/>
	);

	const risk = Math.round(Number(summary?.risk?.score) || 0);
	const rm = riskMeta(risk);
	const stats = summary ? (
		<PageStats count={6}>
			<StatPill
				icon={Gauge}
				iconClass={rm.text}
				label="Risk score"
				short="Risk"
				value={<CountUp value={risk} />}
				valueClass={rm.text}
				suffix="of 100"
				onClick={() => goTo("hosts")}
			/>
			<StatPill
				icon={Bug}
				iconClass="text-primary-600"
				label="Open CVEs"
				short="CVEs"
				value={<CountUp value={totals.cves ?? 0} />}
				onClick={() => goTo("cves")}
			/>
			<StatPill
				icon={ShieldAlert}
				iconClass="text-danger-600"
				label="Critical"
				value={<CountUp value={totals.critical ?? 0} />}
				suffix={totals.high ? `${totals.high} high` : undefined}
				onClick={() => goTo("cves", { severity: "critical" })}
			/>
			<StatPill
				icon={Siren}
				iconClass="text-danger-700"
				label="Known exploited"
				short="KEV"
				value={<CountUp value={totals.kev ?? 0} />}
				onClick={() => goTo("cves", { kev: "1" })}
			/>
			<StatPill
				icon={Wrench}
				iconClass="text-success-600"
				label="Fixable now"
				short="Fixable"
				value={<CountUp value={totals.fixable ?? 0} />}
				suffix={totals.no_fix ? `${totals.no_fix} no fix` : undefined}
				onClick={() => goTo("cves", { status: "fixable" })}
			/>
			<StatPill
				icon={Server}
				iconClass="text-secondary-600"
				label="Hosts scanned"
				short="Scanned"
				value={
					<CountUp
						value={`${totals.hosts_scanned ?? 0}/${totals.hosts_total ?? 0}`}
					/>
				}
				onClick={() => goTo("scans")}
			/>
		</PageStats>
	) : null;

	const overlays = (
		<>
			<CveDrawer
				key={cveId || "none"}
				cveId={cveId}
				onClose={closeCve}
				canManage={canManage}
				onPatch={(target) => {
					closeCve();
					setPatchTarget(target);
				}}
			/>
			<PatchActionWizard
				target={patchTarget}
				onClose={() => setPatchTarget(null)}
			/>
		</>
	);

	if (summaryQ.isLoading) {
		return (
			<>
				{header}
				<LoadingBlock />
			</>
		);
	}

	if (summaryQ.error) {
		return (
			<>
				{header}
				<ErrorPanel
					error={summaryQ.error}
					onRetry={summaryQ.refetch}
					title="Could not load vulnerability data"
				/>
			</>
		);
	}

	const noHosts = (totals.hosts_total ?? 0) === 0;
	const neverScanned = !noHosts && (totals.hosts_scanned ?? 0) === 0;
	const blocking =
		(noHosts || neverScanned) &&
		(activeTab === "overview" || activeTab === "actions");

	return (
		<div className="flex flex-col gap-4 sm:gap-6">
			{header}
			{stats}

			{blocking && noHosts && (
				<div className="card">
					<EmptyState
						icon={Server}
						title="Enrol a host to start"
						action={
							<Link
								to="/hosts"
								className="btn-primary inline-flex items-center gap-2 min-h-[44px]"
							>
								<Server className="h-4 w-4" />
								Go to Hosts
							</Link>
						}
					>
						Vulnerability scanning runs on hosts with the PatchMon agent. Add a
						host, then its packages, ports and users are checked here
						automatically.
					</EmptyState>
				</div>
			)}

			{blocking && neverScanned && (
				<div className="card">
					<EmptyState
						icon={ScanSearch}
						title="Run your first vulnerability scan"
						action={
							canScan ? (
								<button
									type="button"
									onClick={() => runScan({ all: true })}
									disabled={scan.isPending}
									className="btn-primary inline-flex items-center gap-2 min-h-[44px] disabled:opacity-50"
								>
									<ScanSearch className="h-4 w-4" />
									Scan {totals.hosts_total}{" "}
									{totals.hosts_total === 1 ? "host" : "hosts"} now
								</button>
							) : null
						}
					>
						{totals.hosts_total}{" "}
						{totals.hosts_total === 1 ? "host is" : "hosts are"} enrolled but
						none has been scanned yet. Agents collect an inventory once a day
						{canScan
							? ", or start one now."
							: readOnly
								? ". Your licence for vulnerability scanning is read-only, so new scans cannot start."
								: ". Ask an administrator to start a scan now."}
					</EmptyState>
				</div>
			)}

			{!blocking && activeTab === "overview" && (
				<OverviewTab
					summary={summary}
					actions={actionsQ.data}
					actionsLoading={actionsQ.isLoading}
					actionsError={actionsQ.error}
					refetchActions={actionsQ.refetch}
					canManage={canManage}
					onPatch={setPatchTarget}
					goTo={(tab, params) =>
						params?.cve ? openCve(params.cve) : goTo(tab, params)
					}
				/>
			)}

			{!blocking && activeTab === "actions" && (
				<ActionsTab
					actions={actionsQ.data}
					isLoading={actionsQ.isLoading}
					error={actionsQ.error}
					refetch={actionsQ.refetch}
					canManage={canManage}
					onPatch={setPatchTarget}
					onViewCve={openCve}
					kind={sp.get("kind") || "all"}
					onKind={(k) => setParam("kind", k)}
				/>
			)}

			{activeTab === "cves" && (
				<CvesTab onOpenCve={openCve} hostName={hostName} />
			)}

			{activeTab === "packages" && (
				<PackagesTab
					canManage={canManage}
					onPatch={setPatchTarget}
					onViewCves={(name) => goTo("cves", { search: name })}
				/>
			)}

			{activeTab === "hosts" && (
				<HostsTab
					canManage={canScan}
					onScan={runScan}
					scanning={scan.isPending}
					onViewHostCves={(h, severity) =>
						goTo("cves", { host_id: h.host_id, severity })
					}
				/>
			)}

			{activeTab === "exposure" && (
				<ExposureTab
					section={sp.get("section") || "port"}
					onSection={(s) => setParam("section", s)}
				/>
			)}

			{activeTab === "scans" && (
				<ScansTab
					canManage={canScan}
					readOnly={canManage && readOnly}
					onScan={runScan}
					scanning={scan.isPending}
				/>
			)}

			{overlays}
		</div>
	);
};

const Vulnerabilities = () => (
	<ModuleGate module="pmvas">
		<VulnerabilitiesPage />
	</ModuleGate>
);

export default Vulnerabilities;
