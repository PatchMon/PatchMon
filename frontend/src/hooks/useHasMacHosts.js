import { useQuery } from "@tanstack/react-query";
import { dashboardAPI } from "../utils/api";
import { hostIsWindows, isMacOSHost } from "../utils/hostPlatform";

const useHasHosts = (matches) => {
	const { data } = useQuery({
		queryKey: ["hostFilterOptions"],
		queryFn: () => dashboardAPI.getHostFilterOptions().then((res) => res.data),
		staleTime: 5 * 60 * 1000,
	});
	return (data?.osDistribution || []).some(
		(row) => row.count > 0 && matches({ os_type: row.os_type || row.name }),
	);
};

export const useHasMacHosts = () => useHasHosts(isMacOSHost);

export const useHasWindowsHosts = () => useHasHosts(hostIsWindows);
