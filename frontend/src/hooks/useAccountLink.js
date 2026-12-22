import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import {
	accountLinkBillingQuery,
	accountLinkStatusQuery,
} from "../queries/pageQueries";
import {
	accountLinkView,
	errorCode,
	LINK_CHANGED_CODES,
} from "../utils/accountLink";

export const useAccountLink = (enabled) => {
	const [page, setPage] = useState(1);
	const statusQuery = useQuery({ ...accountLinkStatusQuery, enabled });
	const status = enabled ? statusQuery.data : undefined;
	const readable = accountLinkView(status) === "figures";
	const summaryQuery = useQuery({
		...accountLinkBillingQuery(1),
		enabled: readable,
	});
	const invoicesQuery = useQuery({
		...accountLinkBillingQuery(page),
		enabled: readable,
	});

	const changed = [summaryQuery.error, invoicesQuery.error].find(
		(error) => accountLinkView(status, error) !== "figures",
	);
	const { refetch: refetchStatus } = statusQuery;
	useEffect(() => {
		if (LINK_CHANGED_CODES.includes(errorCode(changed))) refetchStatus();
	}, [changed, refetchStatus]);

	return {
		view: accountLinkView(status, changed),
		status,
		checking: statusQuery.isFetching,
		summaryQuery,
		invoicesQuery,
		page,
		setPage,
	};
};
