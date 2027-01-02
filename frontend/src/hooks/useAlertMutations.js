import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useToast } from "../contexts/ToastContext";
import {
	actionErrorSentence,
	applyAction,
	applyAssignment,
	withServerReason,
} from "../utils/alertHandling";
import { alertsAPI } from "../utils/api";

export const alertDetailKey = (id) => ["alert", id];

const patchCaches = async (queryClient, alertId, patch) => {
	await Promise.all([
		queryClient.cancelQueries({ queryKey: ["alerts", "page"] }),
		queryClient.cancelQueries({ queryKey: alertDetailKey(alertId) }),
	]);
	const snapshot = [
		...queryClient.getQueriesData({ queryKey: ["alerts", "page"] }),
		[
			alertDetailKey(alertId),
			queryClient.getQueryData(alertDetailKey(alertId)),
		],
	];
	queryClient.setQueriesData({ queryKey: ["alerts", "page"] }, (old) =>
		Array.isArray(old?.data)
			? {
					...old,
					data: old.data.map((a) => (a.id === alertId ? patch(a) : a)),
				}
			: old,
	);
	queryClient.setQueryData(alertDetailKey(alertId), (old) =>
		old ? patch(old) : old,
	);
	return { snapshot };
};

const restore = (queryClient, context) => {
	for (const [key, data] of context?.snapshot || []) {
		queryClient.setQueryData(key, data);
	}
};

const settle = (queryClient, alertId) => {
	queryClient.invalidateQueries({ queryKey: ["alerts"] });
	queryClient.invalidateQueries({ queryKey: ["alert-stats"] });
	queryClient.invalidateQueries({ queryKey: alertDetailKey(alertId) });
	queryClient.invalidateQueries({ queryKey: ["alert-history", alertId] });
};

export const useAlertMutations = ({ me, actions = [] }) => {
	const queryClient = useQueryClient();
	const toast = useToast();

	const performAction = useMutation({
		mutationFn: ({ alertId, action }) =>
			alertsAPI.performAlertAction(alertId, action),
		onMutate: ({ alertId, action }) => {
			const def = actions.find((a) => a.name === action);
			return patchCaches(queryClient, alertId, (a) =>
				applyAction(a, action, {
					me,
					isStateAction: Boolean(def?.is_state_action),
				}),
			);
		},
		onError: (error, { action }, context) => {
			restore(queryClient, context);
			const def = actions.find((a) => a.name === action);
			toast.error(
				withServerReason(actionErrorSentence(action, def?.display_name), error),
			);
		},
		onSettled: (_d, _e, { alertId }) => settle(queryClient, alertId),
	});

	const assign = useMutation({
		mutationFn: ({ alertId, user }) =>
			user
				? alertsAPI.assignAlert(alertId, user.id)
				: alertsAPI.unassignAlert(alertId),
		onMutate: ({ alertId, user }) =>
			patchCaches(queryClient, alertId, (a) => applyAssignment(a, user)),
		onError: (error, { user }, context) => {
			restore(queryClient, context);
			const sentence = !user
				? "Could not remove the assignee."
				: user.id === me?.id
					? "Could not assign the alert to you."
					: "Could not assign the alert.";
			toast.error(withServerReason(sentence, error));
		},
		onSettled: (_d, _e, { alertId }) => settle(queryClient, alertId),
	});

	return { performAction, assign };
};
