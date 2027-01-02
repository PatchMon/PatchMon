import { Navigate, useParams } from "react-router-dom";
import { WORKSPACES_PATH } from "./workspaceText";

const MovedWorkspaces = () => {
	const { "*": rest } = useParams();
	return <Navigate to={`${WORKSPACES_PATH}/${rest}`} replace />;
};

export default MovedWorkspaces;
