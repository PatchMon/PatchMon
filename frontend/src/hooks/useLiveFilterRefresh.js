import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";

export const LIVE_FILTER_REFETCH_MS = 30000;
export const LIVE_FILTER_ALL_REFETCH_MS = 60000;
export const LIVE_FILTER_FACETS = ["reporting", "connection"];

export const liveFilterRefetchInterval = (active, allMode) => {
	if (!active) return false;
	return allMode ? LIVE_FILTER_ALL_REFETCH_MS : LIVE_FILTER_REFETCH_MS;
};

export const useLiveFilterRefresh = ({
	active,
	connectedCount,
	listQueryKey,
}) => {
	const queryClient = useQueryClient();
	const previous = useRef(connectedCount);

	useEffect(() => {
		const before = previous.current;
		previous.current = connectedCount;
		if (!active || connectedCount == null || before == null) return;
		if (before === connectedCount) return;
		if (listQueryKey) {
			queryClient.invalidateQueries({ queryKey: listQueryKey, exact: true });
		}
		for (const facet of LIVE_FILTER_FACETS) {
			queryClient.invalidateQueries({ queryKey: ["hosts", "facets", facet] });
		}
	}, [active, connectedCount, listQueryKey, queryClient]);
};
