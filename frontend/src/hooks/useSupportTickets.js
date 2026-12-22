import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState, useSyncExternalStore } from "react";
import { useAuth } from "../contexts/AuthContext";
import {
	accountLinkStatusQuery,
	supportCoverQuery,
	supportTicketQuery,
	supportTicketsQuery,
} from "../queries/pageQueries";
import {
	answerExpired,
	browserView,
	isBrowserCode,
	retryWaitMs,
} from "../utils/accountLink";
import { storedUserId } from "../utils/storedUser";
import {
	COVER_MAX_AGE_MS,
	supportView,
	TICKET_LIST_MAX_AGE_MS,
} from "../utils/supportTickets";
import { draftGeneration, subscribeDrafts } from "../utils/ticketDrafts";
import { useBrowserProof } from "./useBrowserProof";
import { useDeadline } from "./useDeadline";
import { useTick } from "./useTick";

const waitUntil = (query) => {
	const wait = retryWaitMs(query.error);
	return wait ? query.errorUpdatedAt + wait : 0;
};

export const useSupportTickets = ({ allowed, state, page, reference }) => {
	const { user, userChanged } = useAuth();
	const userId = user?.id;
	const enabled = allowed && Boolean(userId);
	const statusQuery = useQuery({ ...accountLinkStatusQuery(userId), enabled });
	const status = enabled ? statusQuery.data : undefined;
	const connectedAs = browserView(status?.me) ? null : (status?.me?.as ?? null);
	const generation = useSyncExternalStore(subscribeDrafts, draftGeneration);
	const queryClient = useQueryClient();
	const confirmOwner = async () => {
		const stored = storedUserId();
		if (!connectedAs || (stored && stored !== userId)) return false;
		const now = await queryClient.fetchQuery({
			...accountLinkStatusQuery(userId),
			staleTime: 0,
		});
		const code = browserView(now?.me);
		if (code) throw { response: { data: { code } } };
		return now?.me?.as === connectedAs;
	};
	const readable = supportView(status) === "tickets";

	const coverQuery = useQuery({
		...supportCoverQuery(userId),
		enabled: enabled && status?.available === true,
	});
	const listQuery = useQuery({
		...supportTicketsQuery(userId, connectedAs, state, page),
		enabled: readable && !reference,
	});
	const ticketQuery = useQuery({
		...supportTicketQuery(userId, connectedAs, reference),
		enabled: readable && Boolean(reference),
	});

	const refused = [listQuery.data, ticketQuery.data].find((d) => d?.refusal);
	const answered = [listQuery, ticketQuery].find(
		(q) => q.data?.refusal && !q.isFetching,
	);
	const browserLost = useBrowserProof(userId, status, answered?.data.refusal);
	const { refetch: refetchStatus } = statusQuery;
	useEffect(() => {
		if (refused && !isBrowserCode(refused.refusal)) refetchStatus();
	}, [refused, refetchStatus]);
	const listGone = listQuery.error?.response?.status === 404;
	useEffect(() => {
		if (listGone) refetchStatus();
	}, [listGone, refetchStatus]);

	const now = useTick();
	const listWaitMs = useDeadline(waitUntil(listQuery));
	const ticketWaitMs = useDeadline(waitUntil(ticketQuery));
	const fresh = (query, maxAge) =>
		query.data && !answerExpired(query.data, query.dataUpdatedAt, now, maxAge)
			? query.data
			: undefined;

	const cover = fresh(coverQuery, COVER_MAX_AGE_MS);
	// An unknown cover must not open a form that a known one has locked.
	const [locked, setLocked] = useState(false);
	const saysLocked =
		typeof cover?.included === "boolean" ? !cover.included : locked;
	if (saysLocked !== locked) setLocked(saysLocked);

	return {
		userId,
		connectedAs,
		// Without a connected account the owner is unknown, never the last person seen.
		newcomer: `${generation}|${userId}|`,
		draftOwner: `${generation}|${userId}|${connectedAs ?? ""}`,
		confirmOwner,
		browserLost,
		refetchStatus,
		recheck: () => {
			refetchStatus();
			coverQuery.refetch();
		},
		userChanged,
		settled: !statusQuery.isPending,
		status,
		view: supportView(status, refused?.refusal ?? null),
		unproven: browserView(status?.me, refused?.refusal) !== null,
		locked: saysLocked,
		cover: {
			data: cover,
			loading: coverQuery.isPending,
		},
		list: {
			data: fresh(listQuery, TICKET_LIST_MAX_AGE_MS),
			error: listQuery.error,
			isFetching: listQuery.isFetching,
			isRefetchError: listQuery.isRefetchError,
			waitMs: listWaitMs,
			refetch: listQuery.refetch,
		},
		ticket: {
			data: ticketQuery.data,
			error: ticketQuery.error,
			isFetching: ticketQuery.isFetching,
			waitMs: ticketWaitMs,
			refetch: ticketQuery.refetch,
		},
	};
};
