import { lazy, Suspense, useEffect, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import Dashboard from "../../pages/Dashboard";
import { pageLoaders } from "../../utils/routePrefetch";
import AlertsOverview from "../alerting/AlertsOverview";
import ComplianceOverview from "../compliance/ComplianceOverview";
import PageHeader from "../layout/PageHeader";
import ConnectBanner from "../licence/ConnectBanner";
import { RegisterBanner } from "../licence/RegisterPrompt";
import PatchingOverview from "../patching/PatchingOverview";
import LoadingBlock from "../ui/LoadingBlock";
import BackupPasswordReminder from "./BackupPasswordReminder";
import DashboardTabStrip, { tabPath } from "./DashboardTabStrip";
import {
	CALENDAR_TAB_ID,
	resolveDashboardTab,
	useDashboardTabs,
} from "./useDashboardTabs";

const VulnerabilitiesOverview = lazy(pageLoaders.VulnerabilitiesOverview);

const TAB_CONTENT = {
	patching: PatchingOverview,
	compliance: ComplianceOverview,
	vulnerabilities: VulnerabilitiesOverview,
	alerts: AlertsOverview,
};

const DashboardTabs = () => {
	const { tabs, stripTabs, ready } = useDashboardTabs();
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
		if (id === CALENDAR_TAB_ID) {
			navigate(tabPath(id));
			return;
		}
		navigate({ search: `?tab=${id}` });
	};

	if (waiting) return <LoadingBlock />;

	const Content = TAB_CONTENT[activeTab];
	const editingOverview = editing && !Content;

	return (
		<>
			<RegisterBanner />
			{!editingOverview && <BackupPasswordReminder />}
			{!editingOverview && <ConnectBanner />}
			{ready && !editingOverview && stripTabs.length > 1 && (
				<PageHeader
					toolbar={
						<DashboardTabStrip
							tabs={stripTabs}
							active={activeTab}
							onSelect={selectTab}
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
