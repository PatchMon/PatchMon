import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useMemo } from "react";
import { useToast } from "../../contexts/ToastContext";
import { userPreferencesQuery } from "../../queries/pageQueries";
import { userPreferencesAPI } from "../../utils/api";
import { isUnknown } from "../../utils/loadErrors";
import { sanitiseHidden } from "./calendarModel";

const KEY = userPreferencesQuery.queryKey;

const readHidden = (data) =>
	sanitiseHidden(data?.ui_preferences?.calendar_hidden);

export const useCalendarPrefs = () => {
	const queryClient = useQueryClient();
	const { error: showError } = useToast();
	const prefs = useQuery(userPreferencesQuery);
	const loaded = !isUnknown(prefs);

	const mutation = useMutation({
		scope: { id: "calendar-preferences" },
		mutationFn: ({ patch }) => userPreferencesAPI.update(patch),
		onMutate: async ({ patch }) => {
			await queryClient.cancelQueries({ queryKey: KEY });
			const previous = queryClient.getQueryData(KEY);
			queryClient.setQueryData(KEY, (old) => ({
				...(old ?? {}),
				ui_preferences: { ...(old?.ui_preferences ?? {}), ...patch },
			}));
			return { previous };
		},
		onError: (_error, { quiet }, context) => {
			if (context?.previous !== undefined) {
				queryClient.setQueryData(KEY, context.previous);
			}
			if (!quiet) showError("Could not save your calendar preferences");
		},
		onSettled: () => queryClient.invalidateQueries({ queryKey: KEY }),
	});

	const { mutate } = mutation;

	const updateHidden = useCallback(
		(updater) => {
			const data = queryClient.getQueryData(KEY);
			if (!data) {
				showError(
					"Your calendar preferences are not loaded, so nothing was saved",
				);
				return;
			}
			const current = readHidden(data);
			const next = updater(current);
			if (next === current) return;
			mutate({ patch: { calendar_hidden: next } });
		},
		[queryClient, mutate, showError],
	);

	const saveFilters = useCallback(
		(filters) => {
			if (!loaded) return;
			mutate({ patch: { calendar_filters: filters }, quiet: true });
		},
		[mutate, loaded],
	);

	const hidden = useMemo(() => readHidden(prefs.data), [prefs.data]);

	return {
		ready: prefs.isFetched,
		loaded,
		savedFilters: prefs.data?.ui_preferences?.calendar_filters,
		hidden,
		updateHidden,
		saveFilters,
	};
};
