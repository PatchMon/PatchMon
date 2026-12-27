import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertCircle } from "lucide-react";
import { useState } from "react";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { portalAPI } from "../../utils/api";
import { shouldRetryQuery } from "../../utils/license";
import { failedToLoad } from "../../utils/loadErrors";
import LoadError from "../LoadError";
import Toggle from "../ui/Toggle";

export const PORTAL_SETTINGS_KEY = ["portalSigninSettings"];

export const portalSettingsQuery = {
	queryKey: PORTAL_SETTINGS_KEY,
	queryFn: () =>
		portalAPI
			.getSettings()
			.then((res) => res.data)
			.catch((err) => {
				if (err.response?.status === 404) return null;
				throw err;
			}),
	retry: (count, error) =>
		error?.response?.status === 503 && shouldRetryQuery(count, error),
};

const PortalSignInSettings = () => {
	const queryClient = useQueryClient();
	const confirm = useConfirm();
	const { user } = useAuth();
	const [refusal, setRefusal] = useState("");
	const settingsQuery = useQuery(portalSettingsQuery);
	const { data } = settingsQuery;

	const save = useMutation({
		mutationFn: (enabled) =>
			portalAPI.updateSettings(enabled).then((res) => res.data),
		onMutate: async (enabled) => {
			await queryClient.cancelQueries({
				queryKey: PORTAL_SETTINGS_KEY,
				exact: true,
			});
			const previous = queryClient.getQueryData(PORTAL_SETTINGS_KEY);
			queryClient.setQueryData(PORTAL_SETTINGS_KEY, (old) =>
				old ? { ...old, portal_signin_enabled: enabled } : old,
			);
			return { previous };
		},
		onError: (error, _enabled, context) => {
			if (context?.previous !== undefined) {
				queryClient.setQueryData(PORTAL_SETTINGS_KEY, context.previous);
			}
			setRefusal(
				error.response?.data?.error ||
					"Failed to save the PatchMon account sign-in setting",
			);
		},
		onSettled: () =>
			queryClient.invalidateQueries({ queryKey: PORTAL_SETTINGS_KEY }),
	});

	if (failedToLoad(settingsQuery)) {
		return (
			<LoadError
				query={settingsQuery}
				what="the PatchMon account sign-in setting"
			/>
		);
	}
	if (!data) return null;

	const canChange = data.can_change === true;

	const handleChange = async (enabled) => {
		setRefusal("");
		if (!enabled && user?.has_password === false) {
			const confirmed = await confirm({
				title: "Turn off PatchMon account sign-in",
				subtitle: null,
				message:
					"Your account has no PatchMon password. If you have no other way to sign in, you will not be able to sign in again after you sign out.",
				warning:
					"Set a password in My Profile first, or make sure another superadmin can turn this back on.",
				confirmLabel: "Turn off",
			});
			if (!confirmed) return;
		}
		save.mutate(enabled);
	};

	return (
		<div className="bg-white dark:bg-secondary-800 border border-secondary-200 dark:border-secondary-600 rounded-lg p-4 space-y-3">
			<h3 className="font-medium text-secondary-900 dark:text-white">
				PatchMon account sign-in
			</h3>
			<Toggle
				checked={data.portal_signin_enabled === true}
				onChange={handleChange}
				disabled={!canChange}
				loading={save.isPending}
				label="Continue with your PatchMon account"
				description="Lets users sign in with the account they use for the client portal. Only users who already exist here can sign in this way, and two-factor authentication is still asked for."
			/>
			{refusal && (
				<div
					role="alert"
					className="flex gap-2 bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-3"
				>
					<AlertCircle className="h-5 w-5 flex-shrink-0 text-danger-600 dark:text-danger-400" />
					<p className="text-sm text-danger-700 dark:text-danger-300">
						{refusal}
					</p>
				</div>
			)}
			<p className="text-xs text-secondary-500 dark:text-secondary-400">
				{canChange
					? "The button is not offered while Disable local auth is on."
					: "Only a superadmin can change this. The button is not offered while Disable local auth is on."}
			</p>
		</div>
	);
};

export default PortalSignInSettings;
