import {
	keepPreviousData,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import { useCallback, useMemo } from "react";
import { useAuth } from "../../contexts/AuthContext";
import { useToast } from "../../contexts/ToastContext";
import { userPreferencesQuery } from "../../queries/pageQueries";
import { dashboardAPI, userPreferencesAPI } from "../../utils/api";

export const MAX_FAVOURITE_HOSTS = 50;
export const FAVOURITE_HOSTS_REFRESH_MS = 60 * 1000;
export const FAVOURITE_HOSTS_KEY = ["hosts", "favourites"];
export const FAVOURITES_FULL_TEXT = `You can have up to ${MAX_FAVOURITE_HOSTS} favourite hosts. Remove one to add another.`;
export const FAVOURITES_NOT_LOADED_TEXT =
	"Your favourites are not loaded, so nothing can be saved";

const KEY = userPreferencesQuery.queryKey;
const MUTATION_KEY = ["favourite-hosts"];

const readFavourites = (data) => {
	const saved = data?.ui_preferences?.favourite_hosts;
	if (!Array.isArray(saved)) return [];
	return [...new Set(saved.filter((id) => typeof id === "string" && id))].slice(
		0,
		MAX_FAVOURITE_HOSTS,
	);
};

const writeFavourites = (queryClient, update) =>
	queryClient.setQueryData(KEY, (old) =>
		old
			? {
					...old,
					ui_preferences: {
						...(old.ui_preferences ?? {}),
						favourite_hosts: update(readFavourites(old)),
					},
				}
			: old,
	);

export const favouriteHostsQuery = (ids) => ({
	queryKey: [...FAVOURITE_HOSTS_KEY, ids],
	queryFn: () =>
		dashboardAPI
			.getHosts({
				filter: "selected",
				selected: ids.join(","),
				limit: MAX_FAVOURITE_HOSTS,
			})
			.then((res) => res.data),
	enabled: ids.length > 0,
	placeholderData: keepPreviousData,
	staleTime: FAVOURITE_HOSTS_REFRESH_MS,
	refetchInterval: FAVOURITE_HOSTS_REFRESH_MS,
	refetchIntervalInBackground: false,
});

const preferencesEntry = (queryClient) =>
	queryClient.getQueryCache().find({ queryKey: KEY });

const goneIds = (queryClient, ids) => {
	const state = queryClient.getQueryState(favouriteHostsQuery(ids).queryKey);
	if (state?.status !== "success" || !Array.isArray(state.data?.items))
		return [];
	const found = new Set(state.data.items.map((host) => host.id));
	return ids.filter((id) => !found.has(id));
};

const applyChange = (ids, { id, add, gone }) => {
	const kept = ids.filter((other) => other === id || !gone.includes(other));
	if (!add) return kept.filter((other) => other !== id);
	return kept.includes(id) ? kept : [...kept, id];
};

const undoChange = (ids, { id, add, index }) => {
	const rest = ids.filter((other) => other !== id);
	return add ? rest : [...rest.slice(0, index), id, ...rest.slice(index)];
};

export const useFavouriteHosts = () => {
	const queryClient = useQueryClient();
	const { error: showError, info: showInfo } = useToast();
	const { user } = useAuth();
	const userId = user?.id;
	const { data } = useQuery(userPreferencesQuery);
	const loaded = data !== undefined;
	const favourites = useMemo(() => readFavourites(data), [data]);
	const { data: found } = useQuery({
		...favouriteHostsQuery(favourites),
		enabled: favourites.length >= MAX_FAVOURITE_HOSTS,
		refetchInterval: false,
	});
	const favouriteSet = useMemo(() => new Set(favourites), [favourites]);

	const { mutate } = useMutation({
		mutationKey: MUTATION_KEY,
		scope: { id: "favourite-hosts" },
		mutationFn: async (change) => {
			const latest = await userPreferencesQuery.queryFn();
			return userPreferencesAPI.update({
				for_user: change.userId,
				favourite_hosts: applyChange(readFavourites(latest), change),
			});
		},
		onError: (_error, change) => {
			if (preferencesEntry(queryClient) !== change.entry) return;
			writeFavourites(queryClient, (ids) => undoChange(ids, change));
			showError("Could not save your favourite hosts");
		},
		onSettled: () => {
			if (queryClient.isMutating({ mutationKey: MUTATION_KEY }) > 1) return;
			return queryClient.invalidateQueries({ queryKey: KEY });
		},
	});

	const toggle = useCallback(
		(id) => {
			const latest = queryClient.getQueryData(KEY);
			if (!latest || !userId) {
				showError(FAVOURITES_NOT_LOADED_TEXT);
				return;
			}
			const current = readFavourites(latest);
			const index = current.indexOf(id);
			const change = {
				id,
				add: index === -1,
				index,
				gone: goneIds(queryClient, current),
				userId,
				entry: preferencesEntry(queryClient),
			};
			const next = applyChange(current, change);
			if (next.length > MAX_FAVOURITE_HOSTS) {
				showInfo(FAVOURITES_FULL_TEXT);
				return;
			}
			queryClient.cancelQueries({ queryKey: KEY });
			writeFavourites(queryClient, () => next);
			mutate(change);
		},
		[queryClient, mutate, showError, showInfo, userId],
	);

	const isFavourite = useCallback((id) => favouriteSet.has(id), [favouriteSet]);
	const full =
		favourites.length >= MAX_FAVOURITE_HOSTS &&
		(!found || goneIds(queryClient, favourites).length === 0);

	return {
		favourites,
		loaded,
		full,
		isFavourite,
		toggle,
		max: MAX_FAVOURITE_HOSTS,
	};
};

export default useFavouriteHosts;
