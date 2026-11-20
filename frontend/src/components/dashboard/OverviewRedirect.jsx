import { Navigate, useSearchParams } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useDashboardTabs } from "./useDashboardTabs";

const OverviewRedirect = ({ tab, children }) => {
	const [searchParams] = useSearchParams();
	const { canViewDashboard } = useAuth();
	const { tabs, ready } = useDashboardTabs();

	if (searchParams.get("tab") !== "overview" || !canViewDashboard()) {
		return children;
	}
	if (!ready) return null;
	if (!tabs.some((t) => t.id === tab)) return <Navigate to="/" replace />;

	const next = new URLSearchParams({ tab });
	for (const [key, value] of searchParams) {
		if (key !== "tab") next.append(key, value);
	}
	return <Navigate to={`/?${next.toString()}`} replace />;
};

export default OverviewRedirect;
