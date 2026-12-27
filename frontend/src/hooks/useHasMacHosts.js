import { useQuery } from "@tanstack/react-query";
import { dashboardAPI } from "../utils/api";
import { hostIsWindows, isMacOSHost } from "../utils/hostPlatform";

const useHasHosts = (matches, enabled = true) => {
	const { data } = useQuery({
		queryKey: ["hostFilterOptions"],
		queryFn: () => dashboardAPI.getHostFilterOptions().then((res) => res.data),
		staleTime: 5 * 60 * 1000,
		enabled,
	});
	return (data?.osDistribution || []).some(
		(row) => row.count > 0 && matches({ os_type: row.os_type || row.name }),
	);
};

export const useHasMacHosts = (enabled = true) =>
	useHasHosts(isMacOSHost, enabled);

export const useHasWindowsHosts = () => useHasHosts(hostIsWindows);
