import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { accountLinkStatusQuery } from "../queries/pageQueries";
import { browserView, errorCode } from "../utils/accountLink";
import { supportEnrolmentAPI } from "../utils/api";
import { joinFailure } from "../utils/firstTicket";
import {
	cancelSendNow,
	draftKey,
	isUnsent,
	moveDraft,
	writeDraft,
} from "../utils/ticketDrafts";
import { useDraft } from "./useTicketSend";

const stageOf = ({ failure, linked }, enrolment) => {
	if (linked) return "linked";
	if (failure?.denied) return "denied";
	if (enrolment?.status === "awaiting_owner") return "waiting";
	return enrolment?.status === "enrolling" ? "code" : "offer";
};

export const useFirstTicket = (link, { writing }) => {
	const queryClient = useQueryClient();
	const { userId, status, view, connectedAs, newcomer, refetchStatus } = link;
	const me = status?.me;
	const [saved, setSaved] = useState({});
	const state = saved.owner === newcomer ? saved : {};
	const running = useRef(false);

	const denied = state.failure?.denied === true;
	// A refusal stays on screen, although the answers read after it no longer offer a code.
	const offered =
		status?.available === true &&
		(denied || me?.can_enrol === true) &&
		status.server?.status !== "copied" &&
		browserView(me) !== "other_address" &&
		view !== "tickets" &&
		!link.locked &&
		(denied || link.cover.data?.joins_open !== false);
	const stage = stageOf(state, me?.enrolment);

	const draftId = draftKey(newcomer, "new");
	const draft = useDraft(draftId);
	const writable = offered && !["waiting", "denied"].includes(stage);
	const held = writing && draft.held === true && isUnsent(draft);

	const settled = view === "tickets" && Boolean(saved.linked || saved.failure);
	useEffect(() => {
		if (settled) setSaved({});
	}, [settled]);

	const ownDraftId = draftKey(link.draftOwner, "new");
	// Which ticket may go out by itself: only the one that waits on the page at that moment.
	const heldNow = useRef(null);
	useEffect(() => {
		heldNow.current = held ? draftId : null;
		return () => {
			heldNow.current = null;
		};
	}, [held, draftId]);
	useEffect(() => {
		return writing ? cancelSendNow : undefined;
	}, [writing]);

	const waitingToMove = draft.meta?.first === true && isUnsent(draft);
	useEffect(() => {
		if (view !== "tickets" || !connectedAs || !waitingToMove) return;
		const moved = moveDraft(draftId, ownDraftId, {
			meta: { userId, connectedAs },
			held: false,
			notSent: true,
		});
		if (!moved) writeDraft(draftId, { sendNow: false, meta: { userId } });
	}, [view, connectedAs, waitingToMove, draftId, ownDraftId, userId]);

	const update = (change) =>
		setSaved((now) => ({
			...(now.owner === newcomer ? now : {}),
			owner: newcomer,
			...change,
		}));
	const remember = ({ status: step, expires_at }) =>
		queryClient.setQueryData(
			accountLinkStatusQuery(userId).queryKey,
			(old) =>
				old && {
					...old,
					me: { ...old.me, enrolment: { status: step, expires_at } },
				},
		);

	const run = async (step, call) => {
		if (running.current) return false;
		running.current = true;
		const failed = step === "send" ? "sendFailure" : "failure";
		update({ busy: step, [failed]: null, acted: true });
		try {
			const { data } = await call();
			if (data?.status === "linked") {
				if (heldNow.current === draftId) writeDraft(draftId, { sendNow: true });
				update({ linked: true });
			} else {
				remember(data);
				update({ sentTo: data.sent_to ?? null, failure: null });
			}
			await refetchStatus();
			update({ busy: null });
			return false;
		} catch (error) {
			if (errorCode(error) === "user_changed") {
				update({ busy: null });
				link.userChanged();
				return false;
			}
			const failure = joinFailure(error, step);
			update({
				busy: null,
				[failure.denied ? "failure" : failed]: failure,
			});
			if (failure.recheck) link.recheck();
			return failure.keepCode === true;
		} finally {
			running.current = false;
		}
	};

	return {
		offered,
		loading: offered && !denied && link.cover.loading,
		stage,
		enrolment: me?.enrolment,
		canConnect: me?.can_connect === true,
		busy: state.busy ?? null,
		failure: state.failure ?? null,
		sendFailure: state.sendFailure ?? null,
		sentTo: state.sentTo ?? null,
		acted: state.acted === true,
		draftId,
		meta: { userId, connectedAs: null, first: true },
		held,
		formShown: writing && writable && !held,
		draftShown: writing && writable,
		canOpen: (id) => writable && id === draftId,
		waiting: offered && !writable,
		hold: () => writeDraft(draftId, { held: true }),
		change: () => writeDraft(draftId, { held: false }),
		sendCode: () =>
			run("send", () =>
				(me?.enrolment
					? supportEnrolmentAPI.resend
					: supportEnrolmentAPI.start)(userId),
			),
		// Not a mutation: its cache would keep the code.
		confirm: (code) =>
			run("confirm", () => supportEnrolmentAPI.confirm(code, userId)),
		retryStatus: () =>
			run("status", async () => ({ data: { status: "linked" } })),
	};
};
