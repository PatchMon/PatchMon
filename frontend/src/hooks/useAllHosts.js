import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { useEffect, useMemo } from "react";
import { flattenHostChunks, hostsAllQuery } from "../queries/pageQueries";

export const useAllHosts = (params, enabled, refetchInterval = false) => {
	const query = useInfiniteQuery({
		...hostsAllQuery(params),
		enabled,
		refetchInterval,
		placeholderData: keepPreviousData,
	});
	const {
		data,
		hasNextPage,
		isFetching,
		isFetchNextPageError,
		isPlaceholderData,
		fetchNextPage,
	} = query;

	const loadedPages = data?.pages?.length ?? 0;

	useEffect(() => {
		if (
			enabled &&
			loadedPages > 0 &&
			hasNextPage &&
			!isFetching &&
			!isPlaceholderData &&
			!isFetchNextPageError
		) {
			fetchNextPage();
		}
	}, [
		enabled,
		loadedPages,
		hasNextPage,
		isFetching,
		isPlaceholderData,
		isFetchNextPageError,
		fetchNextPage,
	]);

	const pages = data?.pages;
	const items = useMemo(() => flattenHostChunks(pages), [pages]);
	const total = pages?.length ? (pages[pages.length - 1]?.total ?? 0) : 0;
	const response = useMemo(
		() =>
			pages ? { items, total, limit: items.length, offset: 0 } : undefined,
		[pages, items, total],
	);
	const loaded = items.length;
	const complete =
		Boolean(pages) &&
		!isPlaceholderData &&
		!hasNextPage &&
		!isFetchNextPageError;

	return {
		response,
		items,
		total,
		loaded,
		complete,
		isLoading: query.isLoading,
		isLoadingMore: Boolean(pages) && !complete && !isFetchNextPageError,
		error: query.error,
		isFetchNextPageError,
		refetch: query.refetch,
		retry: fetchNextPage,
	};
};
