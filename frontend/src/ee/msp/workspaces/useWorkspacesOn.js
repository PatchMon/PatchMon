import { useAuth } from "../../../contexts/AuthContext";
import { useInWorkspace } from "./useInWorkspace";

// Without own workspaces on this server, every page reads as it does on a server that never heard of them.
export const useWorkspacesOn = () => {
	const { entitlements } = useAuth();
	return useInWorkspace() || entitlements?.own_workspaces === true;
};
