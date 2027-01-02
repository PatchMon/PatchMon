import { useQuery } from "@tanstack/react-query";
import { Building2 } from "lucide-react";
import { useAuth } from "../../../contexts/AuthContext";
import { mspMeQuery } from "../mspApi";

const ClientName = ({ collapsed = false }) => {
	const { user } = useAuth();
	const { data } = useQuery(mspMeQuery(user?.id));
	const name = data?.client_name;
	if (!name) return null;
	return (
		<p
			title={name}
			data-testid="client-name"
			className={`flex items-center gap-2 rounded-lg bg-primary-50 px-2 py-1.5 text-sm font-medium text-primary-800 dark:bg-white/10 dark:text-white ${
				collapsed ? "justify-center" : ""
			}`}
		>
			<Building2 className="h-4 w-4 shrink-0" aria-hidden="true" />
			<span className={collapsed ? "sr-only" : "min-w-0 truncate"}>{name}</span>
		</p>
	);
};

export default ClientName;
