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
	LINK_CHANGED_CODES,
	rateLimitMs,
} from "../utils/accountLink";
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
	const connectedAs = status?.me?.as ?? null;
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
	const [, wake] = useState(0);
	useEffect(() => {
		const left = waitUntil - Date.now();
		if (left <= 0) return undefined;
		const timer = setTimeout(() => wake((n) => n + 1), left + 100);
		return () => clearTimeout(timer);
	}, [waitUntil]);

	return {
		view: accountLinkView(status, refusal),
		status,
		checking: statusQuery.isFetching,
		summary: current(summaryQuery, now),
		invoices: current(invoicesQuery, now),
		waitMs: Math.max(waitUntil - now, 0),
		refetchBilling: () => {
			summaryQuery.refetch();
			if (page !== 1) invoicesQuery.refetch();
		},
		page,
		setPage,
	};
};
