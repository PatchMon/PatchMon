import { lazy, Suspense, useEffect, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import Dashboard from "../../pages/Dashboard";
import { pageLoaders, prefetchRoute } from "../../utils/routePrefetch";
import AlertsOverview from "../alerting/AlertsOverview";
import ComplianceOverview from "../compliance/ComplianceOverview";
import PageHeader, { HeaderTabs } from "../layout/PageHeader";
import PatchingOverview from "../patching/PatchingOverview";
import { LoadingBlock } from "../vulnerabilities/shared";
import { resolveDashboardTab, useDashboardTabs } from "./useDashboardTabs";

const VulnerabilitiesOverview = lazy(pageLoaders.VulnerabilitiesOverview);

const TAB_CONTENT = {
	patching: PatchingOverview,
	compliance: ComplianceOverview,
	vulnerabilities: VulnerabilitiesOverview,
	alerts: AlertsOverview,
};

const DashboardTabs = () => {
	const { tabs, ready } = useDashboardTabs();
	const [searchParams, setSearchParams] = useSearchParams();
	const navigate = useNavigate();
	const [editing, setEditing] = useState(false);
	const requested = searchParams.get("tab");
	const activeTab = resolveDashboardTab(tabs, requested);
	const waiting = !ready && requested !== null && requested !== "overview";

	useEffect(() => {
		if (!ready || requested === null || requested === activeTab) return;
		setSearchParams(
			(prev) => {
				const next = new URLSearchParams(prev);
				next.delete("tab");
				return next;
			},
			{ replace: true },
		);
	}, [ready, requested, activeTab, setSearchParams]);

	const selectTab = (id) => {
		if (id === activeTab) return;
		navigate({ search: `?tab=${id}` });
	};

	if (waiting) return <LoadingBlock />;

	const Content = TAB_CONTENT[activeTab];
	const editingOverview = editing && !Content;

	return (
		<>
			{ready && !editingOverview && tabs.length > 1 && (
				<PageHeader
					toolbar={
						<HeaderTabs
							variant="underline"
							tabs={tabs}
							active={activeTab}
							onChange={selectTab}
							onPrefetch={(id) => prefetchRoute(`/?tab=${id}`)}
							label="Dashboard sections"
						/>
					}
				/>
			)}
			<Suspense fallback={<LoadingBlock />}>
				{Content ? (
					<Content key={activeTab} />
				) : (
					<Dashboard onEditModeChange={setEditing} />
				)}
			</Suspense>
		</>
	);
};

export default DashboardTabs;
