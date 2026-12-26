import { useAuth } from "../../contexts/AuthContext";
import { isClientUser } from "./clientUser";

export const useClientMode = () => isClientUser(useAuth().user);
