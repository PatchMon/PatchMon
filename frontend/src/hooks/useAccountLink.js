import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { useAuth } from "../contexts/AuthContext";
import {
	accountLinkBillingQuery,
	accountLinkStatusQuery,
} from "../queries/pageQueries";
import {
	accountLinkView,
	billingExpired,
	browserView,
	LINK_CHANGED_CODES,
	rateLimitMs,
} from "../utils/accountLink";
import { useBrowserProof } from "./useBrowserProof";
import { useDeadline } from "./useDeadline";
import { useTick } from "./useTick";

const current = (query, now) => ({
	data: billingExpired(query.data, query.dataUpdatedAt, now)
		? undefined
		: query.data,
	error: query.error,
	isFetching: query.isFetching,
	isRefetchError: query.isRefetchError,
	refetch: query.refetch,
});

export const useAccountLink = (allowed) => {
	const { user } = useAuth();
	const userId = user?.id;
	const enabled = allowed && Boolean(userId);
	const [page, setPage] = useState(1);
	const statusQuery = useQuery({
		...accountLinkStatusQuery(userId),
		enabled,
	});
	const status = enabled ? statusQuery.data : undefined;
	const connectedAs = browserView(status?.me) ? null : (status?.me?.as ?? null);
	const readable = accountLinkView(status) === "figures";
	const summaryQuery = useQuery({
		...accountLinkBillingQuery(userId, connectedAs, 1),
		enabled: readable,
	});
	const invoicesQuery = useQuery({
		...accountLinkBillingQuery(userId, connectedAs, page),
		enabled: readable,
	});

	const answers = [summaryQuery.data, invoicesQuery.data];
	const refused = answers.find((answer) => answer?.refusal);
	const refusal = refused?.refusal ?? null;
	const answered = [summaryQuery, invoicesQuery].find(
		(q) => q.data?.refusal && !q.isFetching,
	);
	useBrowserProof(userId, status, answered?.data.refusal);
	const { refetch: refetchStatus } = statusQuery;
	useEffect(() => {
		if (LINK_CHANGED_CODES.includes(refused?.refusal)) refetchStatus();
	}, [refused, refetchStatus]);
	const now = useTick();
	const waitUntil = Math.max(
		...[summaryQuery, invoicesQuery].map((q) => {
			const wait = rateLimitMs(q.error);
			return wait ? q.errorUpdatedAt + wait : 0;
		}),
	);
	const waitMs = useDeadline(waitUntil);

	return {
		view: accountLinkView(status, refusal),
		status,
		checking: statusQuery.isFetching,
		summary: current(summaryQuery, now),
		invoices: current(invoicesQuery, now),
		waitMs,
		refetchBilling: () => {
			summaryQuery.refetch();
			if (page !== 1) invoicesQuery.refetch();
		},
		page,
		setPage,
	};
};
