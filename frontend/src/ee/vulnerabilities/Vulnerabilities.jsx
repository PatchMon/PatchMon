import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
	Bug,
	History,
	ListTodo,
	Network,
	Package,
	RefreshCw,
	Server,
} from "lucide-react";
import { useMemo, useState } from "react";
import { useSearchParams } from "react-router-dom";
import PageHeader, {
	HeaderIconButton,
	HeaderTabs,
} from "../../components/layout/PageHeader";
import ModuleGate from "../../components/ModuleGate";
import LoadingBlock from "../../components/ui/LoadingBlock";
import { useAuth } from "../../contexts/AuthContext";
import { useTabParam } from "../../hooks/useTabParam";
import { vulnActionsQuery, vulnSummaryQuery } from "../../queries/pageQueries";
import ActionsTab from "./ActionsTab";
import CveDrawer from "./CveDrawer";
import CvesTab from "./CvesTab";
import ExposureTab from "./ExposureTab";
import HostsTab from "./HostsTab";
import PackagesTab from "./PackagesTab";
import PatchActionWizard from "./PatchActionWizard";
import ScansTab from "./ScansTab";
import { ErrorPanel } from "./shared";
import { useVulnScan } from "./useVulnScan";
import VulnScanButton from "./VulnScanButton";
import VulnSetupState, { vulnSetupNeeded } from "./VulnSetupState";
import VulnStats from "./VulnStats";
import { invalidateVulnData } from "./vulnApi";

export const VULN_TABS = [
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
	const activeTab = TAB_IDS.has(urlTab) ? urlTab : "actions";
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
					<VulnScanButton
						canManage={canManage}
						readOnly={readOnly}
						scan={scan}
					/>
				</>
			}
		/>
	);

	const stats = <VulnStats summary={summary} goTo={goTo} />;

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

	if (summaryQ.error && !summaryQ.data) {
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

	const blocking =
		vulnSetupNeeded(totals, actionsQ.data).blocked && activeTab === "actions";

	return (
		<div className="flex flex-col gap-4 sm:gap-6">
			{header}
			{stats}

			{blocking && (
				<VulnSetupState
					totals={totals}
					cveLimit={summary?.cve_limit}
					canScan={canScan}
					readOnly={readOnly}
					scan={scan}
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
