import { useMutation } from "@tanstack/react-query";
import { useAuth } from "../contexts/AuthContext";
import { useSettings } from "../contexts/SettingsContext";
import { openAccountLink } from "../utils/accountLink";
import { accountLinkAPI } from "../utils/api";
import { portalBaseURL } from "../utils/licenceSignup";

export const useAccountConnect = (returnPath) => {
	const { user } = useAuth();
	const { settings } = useSettings();
	return useMutation({
		mutationFn: async (confirmEmail = null) => {
			const { data } = await accountLinkAPI.cloudStart(
				returnPath,
				confirmEmail,
			);
			openAccountLink(data?.url, portalBaseURL(settings), returnPath, user?.id);
		},
	});
};
