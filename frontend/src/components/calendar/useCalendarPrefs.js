import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useMemo } from "react";
import { useToast } from "../../contexts/ToastContext";
import { userPreferencesQuery } from "../../queries/pageQueries";
import { userPreferencesAPI } from "../../utils/api";
import { sanitiseHidden } from "./calendarModel";

const KEY = userPreferencesQuery.queryKey;

const readHidden = (data) =>
	sanitiseHidden(data?.ui_preferences?.calendar_hidden);

export const useCalendarPrefs = () => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const prefs = useQuery(userPreferencesQuery);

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
			if (!quiet) toast.error("Could not save your calendar preferences");
		},
		onSettled: () => queryClient.invalidateQueries({ queryKey: KEY }),
	});

	const { mutate } = mutation;

	const updateHidden = useCallback(
		(updater) => {
			const current = readHidden(queryClient.getQueryData(KEY));
			const next = updater(current);
			if (next === current) return;
			mutate({ patch: { calendar_hidden: next } });
		},
		[queryClient, mutate],
	);

	const saveFilters = useCallback(
		(filters) => mutate({ patch: { calendar_filters: filters }, quiet: true }),
		[mutate],
	);

	const hidden = useMemo(() => readHidden(prefs.data), [prefs.data]);

	return {
		ready: prefs.isFetched,
		savedFilters: prefs.data?.ui_preferences?.calendar_filters,
		hidden,
		updateHidden,
		saveFilters,
	};
};
