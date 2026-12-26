import { Navigate } from "react-router-dom";
import { useInWorkspace } from "./useInWorkspace";

const MainOnly = ({ children }) =>
	useInWorkspace() ? <Navigate to="/" replace /> : children;

export default MainOnly;
