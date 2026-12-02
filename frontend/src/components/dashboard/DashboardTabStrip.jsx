import { useNavigate } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { pageLoaders, prefetchRoute } from "../../utils/routePrefetch";
import { HeaderTabs } from "../layout/PageHeader";
import { CALENDAR_TAB_ID, useDashboardTabs } from "./useDashboardTabs";

export const tabPath = (id) => {
	if (id === CALENDAR_TAB_ID) return "/calendar";
	if (id === "overview") return "/";
	return `/?tab=${id}`;
};

const prefetchTab = (id) => {
	if (id === CALENDAR_TAB_ID) pageLoaders.Calendar().catch(() => {});
	prefetchRoute(tabPath(id));
};

export const useDashboardStripTabs = () => {
	const { canViewDashboard } = useAuth();
	const { tabs, stripTabs, showCalendar, ready } = useDashboardTabs();
	if (canViewDashboard()) return { tabs, stripTabs, ready };
	return {
		tabs,
		stripTabs: showCalendar
			? stripTabs.filter((tab) => tab.id === CALENDAR_TAB_ID)
			: [],
		ready,
	};
};

const DashboardTabStrip = ({ tabs, active, onSelect }) => {
	const navigate = useNavigate();
	const select =
		onSelect ??
		((id) => {
			if (id !== active) navigate(tabPath(id));
		});
	return (
		<HeaderTabs
			variant="underline"
			tabs={tabs}
			active={active}
			onChange={select}
			onPrefetch={prefetchTab}
			label="Dashboard sections"
		/>
	);
};

export default DashboardTabStrip;
