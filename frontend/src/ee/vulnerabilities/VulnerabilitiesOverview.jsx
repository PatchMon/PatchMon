import { useQuery, useQueryClient } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { useRef } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import PageHeader, {
	HeaderIconButton,
} from "../../components/layout/PageHeader";
import ModuleGate from "../../components/ModuleGate";
import FillView from "../../components/ui/FillView";
import LoadingBlock from "../../components/ui/LoadingBlock";
import { useAuth } from "../../contexts/AuthContext";
import { vulnActionsQuery, vulnSummaryQuery } from "../../queries/pageQueries";
import CveDrawer from "./CveDrawer";
import OverviewTab, { BOARD_QUERY } from "./OverviewTab";
import { ErrorPanel } from "./shared";
import { useVulnActions } from "./useVulnActions";
import { useVulnScan } from "./useVulnScan";
import VulnScanButton from "./VulnScanButton";
import VulnSetupState, { vulnSetupNeeded } from "./VulnSetupState";
import VulnStats from "./VulnStats";
import { invalidateVulnData } from "./vulnApi";

const VulnerabilitiesOverviewContent = () => {
	const queryClient = useQueryClient();
	const navigate = useNavigate();
	const { canManageHosts, entitlements } = useAuth();
	const canManage = canManageHosts();
	const readOnly = entitlements?.modules?.pmvas === "read_only";
	const canScan = canManage && !readOnly;
	const [sp, setSp] = useSearchParams();
	const todo = useVulnActions();

	const summaryQ = useQuery(vulnSummaryQuery);
	const actionsQ = useQuery(vulnActionsQuery);
	const summary = summaryQ.data;
	const totals = summary?.totals || {};
	const scan = useVulnScan();

	const goTo = (tab, params = {}) => {
		const next = new URLSearchParams({ tab });
		for (const [k, v] of Object.entries(params)) {
			if (v !== undefined && v !== null && v !== "" && v !== "all")
				next.set(k, String(v));
		}
		navigate(`/vulnerabilities?${next.toString()}`);
	};

	const setCve = (id) =>
		setSp(
			(prev) => {
				const next = new URLSearchParams(prev);
				if (id) next.set("cve", id);
				else next.delete("cve");
				return next;
			},
			{ replace: true },
		);
	const cveId = sp.get("cve");
	const openCveId = useRef(cveId);
	openCveId.current = cveId;
	const fetching = summaryQ.isFetching || actionsQ.isFetching;

	const header = (
		<PageHeader
			actions={
				<>
					<HeaderIconButton
						icon={RefreshCw}
						label="Refresh vulnerability data"
						onClick={() => invalidateVulnData(queryClient)}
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

	if (summaryQ.isLoading) {
		return (
			<>
				{header}
				<LoadingBlock />
			</>
		);
	}

	if (summaryQ.error && !(summaryQ.data?.totals?.cves > 0)) {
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
		<FillView query={BOARD_QUERY} min={480} className="flex flex-col gap-3">
			{header}
			<VulnStats summary={summary} goTo={goTo} />
			{vulnSetupNeeded(totals, actionsQ.data).blocked ? (
				<VulnSetupState
					totals={totals}
					cveLimit={summary?.cve_limit}
					canScan={canScan}
					readOnly={readOnly}
					scan={scan}
				/>
			) : (
				<OverviewTab
					summary={summary}
					actions={actionsQ.data}
					actionsLoading={actionsQ.isLoading}
					actionsError={actionsQ.error}
					refetchActions={actionsQ.refetch}
					todo={todo}
					goTo={(tab, params) =>
						params?.cve ? setCve(params.cve) : goTo(tab, params)
					}
				/>
			)}
			<CveDrawer
				key={cveId || "none"}
				cveId={cveId}
				onClose={() => setCve(null)}
				canManage={canManage}
				canPatch={todo.canPatch}
				patching={todo.patching}
				onPatch={(id) =>
					todo.patchCve(id, {
						isWanted: () => openCveId.current === id,
						onReady: () => setCve(null),
					})
				}
			/>
			{todo.dialogs}
		</FillView>
	);
};

const VulnerabilitiesOverview = () => (
	<ModuleGate module="pmvas">
		<VulnerabilitiesOverviewContent />
	</ModuleGate>
);

export default VulnerabilitiesOverview;
