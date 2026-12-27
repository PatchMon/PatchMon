import { useQuery } from "@tanstack/react-query";
import { dashboardAPI } from "../utils/api";
import { isMacOSHost } from "../utils/hostPlatform";

export const useHasMacHosts = (enabled = true) => {
	const { data } = useQuery({
		queryKey: ["hostFilterOptions"],
		queryFn: () => dashboardAPI.getHostFilterOptions().then((res) => res.data),
		staleTime: 5 * 60 * 1000,
		enabled,
	});
	return (data?.osDistribution || []).some(
		(row) => row.count > 0 && isMacOSHost({ os_type: row.os_type || row.name }),
	);
};
