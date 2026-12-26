import { useAuth } from "../../../contexts/AuthContext";

// True for people inside an own workspace: they do not run this server and have no licence of their own.
export const useInWorkspace = () => useAuth().tenant?.workspace === true;
