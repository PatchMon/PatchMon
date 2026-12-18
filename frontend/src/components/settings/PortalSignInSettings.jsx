import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useToast } from "../../contexts/ToastContext";
import { portalAPI } from "../../utils/api";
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
	retry: false,
};

const PortalSignInSettings = () => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const { data } = useQuery(portalSettingsQuery);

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
			toast.error(
				error.response?.data?.error ||
					"Failed to save the PatchMon account sign-in setting",
			);
		},
		onSettled: () =>
			queryClient.invalidateQueries({ queryKey: PORTAL_SETTINGS_KEY }),
	});

	if (!data) return null;

	const canChange = data.can_change === true;

	return (
		<div className="bg-white dark:bg-secondary-800 border border-secondary-200 dark:border-secondary-600 rounded-lg p-4 space-y-3">
			<h3 className="font-medium text-secondary-900 dark:text-white">
				PatchMon account sign-in
			</h3>
			<Toggle
				checked={data.portal_signin_enabled === true}
				onChange={(enabled) => save.mutate(enabled)}
				disabled={!canChange}
				loading={save.isPending}
				label="Continue with your PatchMon account"
				description="Lets users sign in with the account they use for the client portal. Only users who already exist here can sign in this way, and two-factor authentication is still asked for."
			/>
			<p className="text-xs text-secondary-500 dark:text-secondary-400">
				{canChange
					? "The button is not offered while Disable local auth is on."
					: "Only a superadmin can change this. The button is not offered while Disable local auth is on."}
			</p>
		</div>
	);
};

export default PortalSignInSettings;
