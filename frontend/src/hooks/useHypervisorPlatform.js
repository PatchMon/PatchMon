import { useQuery } from "@tanstack/react-query";
import { hostFilterOptionsQuery } from "../queries/pageQueries";
import { platformOf } from "../utils/hypervisorText";

export const useHypervisorPlatform = (nodeHostId, known = null) => {
	const { data } = useQuery({ ...hostFilterOptionsQuery, enabled: !known });
	return known || platformOf(data?.hypervisors, nodeHostId);
};
