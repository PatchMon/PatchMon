import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Navigate, Route, Routes } from "react-router-dom";
import ErrorPanel from "../../../components/ErrorPanel";
import UpgradeRequiredContent from "../../../components/UpgradeRequiredContent";
import { licenseEntitlementsQuery } from "../../../queries/pageQueries";
import { clientsModuleState, FLEET_PATH } from "../clientsModule";
import { LoadingBlock } from "../vulnParts";
import NewWorkspace from "./NewWorkspace";
import { useWorkspaces } from "./useWorkspaces";
import WorkspacePage from "./WorkspacePage";

const Workspaces = () => {
	const [first, setFirst] = useState(null);
	const { data, error, isPending, refetch } = useQuery(
		licenseEntitlementsQuery,
	);
	const own = useWorkspaces({ onPage: true });
	if (isPending) return <LoadingBlock />;
	if (error && !data) return <ErrorPanel error={error} onRetry={refetch} />;
	if (!data?.own_workspaces) return <Navigate to={FLEET_PATH} replace />;
	if (!clientsModuleState(data?.modules) && own.workspaces.length === 0) {
		if (own.isPending) return <LoadingBlock />;
		if (own.error) {
			return <ErrorPanel error={own.error} onRetry={own.refetch} />;
		}
		return <UpgradeRequiredContent module="msp_clients" />;
	}
	return (
		<Routes>
			<Route path="new" element={<NewWorkspace onPassword={setFirst} />} />
			<Route
				path=":id"
				element={<WorkspacePage first={first} onPassword={setFirst} />}
			/>
			<Route path="*" element={<Navigate to={FLEET_PATH} replace />} />
		</Routes>
	);
};

export default Workspaces;
