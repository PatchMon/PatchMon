import { accountLinkStatusQuery } from "../queries/pageQueries";
import { browserView } from "./accountLink";
import { accountLinkAPI } from "./api";
import { ACCOUNT_LINK_QUERY_KEY } from "./license";
import { stopSends } from "./ticketDrafts";

const PERSONAL = ["billing", "tickets", "ticket"];

export const forgetPerson = (queryClient, userId) => {
	stopSends();
	queryClient.removeQueries({
		queryKey: [...ACCOUNT_LINK_QUERY_KEY, userId],
		predicate: ({ queryKey, state }) =>
			PERSONAL.includes(queryKey[ACCOUNT_LINK_QUERY_KEY.length + 1]) &&
			(state.data !== undefined || state.fetchStatus !== "idle"),
	});
};

export const browserLost = async (queryClient, userId, code) => {
	const { queryKey } = accountLinkStatusQuery(userId);
	await queryClient.cancelQueries({ queryKey });
	const marked = queryClient.setQueryData(
		queryKey,
		(old) =>
			old && {
				...old,
				me: {
					status: "linked",
					browser: code === "other_address" ? code : "unknown",
					main_url: old.me?.main_url,
					as: null,
					scopes: [],
				},
			},
	);
	forgetPerson(queryClient, userId);
	if (!marked) return;
	try {
		const { data } = await accountLinkAPI.getStatus();
		// A status that contradicts the refusal would start the refused calls again, without end.
		const contradicts =
			data?.me?.status === "linked" && browserView(data.me) === null;
		if (!contradicts && queryClient.getQueryData(queryKey) === marked) {
			queryClient.setQueryData(queryKey, data);
		}
	} catch {}
};
