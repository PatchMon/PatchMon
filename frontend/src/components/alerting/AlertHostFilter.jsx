import { useQuery } from "@tanstack/react-query";
import { X } from "lucide-react";
import { hostNamesQuery } from "../../queries/pageQueries";

const AlertHostFilter = ({ hostId, onClear }) => {
	const { data: hosts } = useQuery(hostNamesQuery);
	const host = hosts?.find((h) => h.id === hostId);
	const name = host?.friendly_name || host?.hostname || "Selected host";
	return (
		<button
			type="button"
			onClick={onClear}
			aria-label={`Remove the host filter: ${name}`}
			className="btn-outline gap-2 max-w-full w-fit text-sm px-3 py-1.5 min-h-[44px] md:min-h-0"
		>
			<span className="truncate">Host: {name}</span>
			<X className="h-4 w-4 flex-shrink-0" aria-hidden="true" />
		</button>
	);
};

export default AlertHostFilter;
