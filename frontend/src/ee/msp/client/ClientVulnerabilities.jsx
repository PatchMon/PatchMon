import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Bug, Network, Package, RefreshCw, Server } from "lucide-react";
import { useSearchParams } from "react-router-dom";
import ErrorPanel from "../../../components/ErrorPanel";
import PageHeader, {
	HeaderIconButton,
	HeaderTabs,
} from "../../../components/layout/PageHeader";
import FillView from "../../../components/ui/FillView";
import { useTabParam } from "../../../hooks/useTabParam";
import { vulnSummaryQuery } from "../../../queries/pageQueries";
import { hostScopeOf } from "../../vulnerabilities/listControls";
import { invalidateVulnData } from "../../vulnerabilities/vulnApi";
import {
	CveDrawer,
	CvesTab,
	ExposureTab,
	FINDING_KINDS,
	HostsTab,
	LoadingBlock,
	PackagesTab,
	VulnStats,
} from "../vulnParts";
import { isClientFinding } from "./vulnScope";

const TABS = [
	{ id: "cves", label: "CVEs", icon: Bug },
	{ id: "packages", label: "Packages", icon: Package },
	{ id: "hosts", label: "Hosts", icon: Server },
	{ id: "exposure", label: "Exposure", icon: Network },
];

const CLIENT_KINDS = FINDING_KINDS.filter(isClientFinding);

const tabOr = (id, fallback) =>
	TABS.some((tab) => tab.id === id) ? id : fallback;

const ClientVulnerabilities = () => {
	const queryClient = useQueryClient();
	const [params, setParams] = useSearchParams();
	const activeTab = tabOr(params.get("tab"), "cves");
	useTabParam(activeTab);
	const summaryQ = useQuery(vulnSummaryQuery);
	const cveId = params.get("cve");
	const hostId = params.get("host_id");
	const hostName = summaryQ.data?.severity_by_host?.find(
		(h) => h.host_id === hostId,
	)?.hostname;

	const goTo = (tab, filters = {}) =>
		setParams({ tab: tabOr(tab, "hosts"), ...filters });

	const setParam = (key, value) =>
		setParams(
			(prev) => {
				const next = new URLSearchParams(prev);
				if (value) next.set(key, value);
				else next.delete(key);
				return next;
			},
			{ replace: true },
		);

	const header = (
		<PageHeader
			tabs={
				<HeaderTabs
					tabs={TABS}
					active={activeTab}
					onChange={(id) => goTo(id)}
					label="Vulnerability sections"
				/>
			}
			actions={
				<HeaderIconButton
					icon={RefreshCw}
					label="Refresh vulnerability data"
					onClick={() => invalidateVulnData(queryClient)}
					disabled={summaryQ.isFetching}
					spinning={summaryQ.isFetching}
				/>
			}
		/>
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

	return (
		<FillView className="flex flex-col gap-3">
			{header}
			<VulnStats summary={summaryQ.data} goTo={goTo} />
			{activeTab === "cves" && (
				<CvesTab
					onOpenCve={(id) => setParam("cve", id)}
					hostName={hostName ?? null}
				/>
			)}
			{activeTab === "packages" && (
				<PackagesTab onViewCves={(name) => goTo("cves", { package: name })} />
			)}
			{activeTab === "hosts" && (
				<HostsTab
					onViewHostCves={(host, severity) =>
						goTo("cves", {
							host_id: host.host_id,
							...(severity === "kev" ? { kev: "1" } : { severity }),
						})
					}
				/>
			)}
			{activeTab === "exposure" && (
				<ExposureTab
					kinds={CLIENT_KINDS}
					allNames={false}
					section={params.get("section") || "port"}
					onSection={(section) => goTo("exposure", { section })}
				/>
			)}
			<CveDrawer
				key={cveId || "none"}
				cveId={cveId}
				onClose={() => setParam("cve", null)}
				showAdvisory={false}
				scope={hostScopeOf(hostId)}
			/>
		</FillView>
	);
};

export default ClientVulnerabilities;
