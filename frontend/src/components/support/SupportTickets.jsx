import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useToast } from "../../contexts/ToastContext";
import { useFirstTicket } from "../../hooks/useFirstTicket";
import { useSupportTickets } from "../../hooks/useSupportTickets";
import { useDraft } from "../../hooks/useTicketSend";
import { supportCoverQuery } from "../../queries/pageQueries";
import { COPIED_TEXT, isBrowserCode } from "../../utils/accountLink";
import { ACCOUNT_LINK_QUERY_KEY } from "../../utils/license";
import {
	coverUsage,
	isTicketReference,
	MAX_TICKET_PAGE,
	SUPPORT_PATH,
} from "../../utils/supportTickets";
import {
	draftKey,
	isUnsent,
	readDraft,
	writeDraft,
} from "../../utils/ticketDrafts";
import { mustLookFirst } from "../../utils/ticketSends";
import BrowserProof from "../licence/BrowserProof";
import ConnectAccount from "../licence/ConnectAccount";
import Panel from "../licence/Panel";
import PortalButton from "../licence/PortalButton";
import PortalLink from "../licence/PortalLink";
import FirstTicket from "./FirstTicket";
import NewTicket from "./NewTicket";
import TicketDetail from "./TicketDetail";
import TicketList from "./TicketList";
import { TicketsCard } from "./TicketsCard";
import UnsentNotice from "./UnsentNotice";

const PURPOSE = "you can raise and follow your support tickets here";

const COPY_FIRST =
	"Copy the text before you continue to the portal, so that you can paste it when you come back.";
const KEPT_HERE =
	"PatchMon keeps the text in this browser tab only. Copy it before you close the tab.";

const CONNECT_PANELS = {
	connect: { title: "Raise tickets here" },
	add_tickets: {
		title: "Add your tickets",
		connectText:
			"Connect again to add your support tickets to this page: the PatchMon portal opens, then brings you back here.",
	},
	reconnect: {
		title: "Connect again",
		text: "The connection to your PatchMon account has ended.",
	},
};

const pageFrom = (value) => {
	const page = Number(value);
	return Number.isInteger(page) && page > 0 && page <= MAX_TICKET_PAGE
		? page
		: 1;
};

const SupportTickets = ({
	enabled,
	access,
	raiseHref,
	portalHref,
	plansHref,
	onPlans,
	lockedCard,
}) => {
	const [params, setParams] = useSearchParams();
	const queryClient = useQueryClient();
	const toast = useToast();
	const asked = params.get("ticket");
	const reference = isTicketReference(asked) ? asked : null;
	const writing = !reference && params.get("new") === "1";
	const state = params.get("state") === "all" ? "all" : "open";
	const page = pageFrom(params.get("page"));
	const link = useSupportTickets({ allowed: enabled, state, page, reference });

	const joining = useFirstTicket(link, { writing });

	const here = reference ?? (writing ? "new" : null);
	const draftId = draftKey(link.draftOwner, here);
	const draft = useDraft(draftId);
	const { locked } = link;
	const carded = isBrowserCode(link.view);
	// A ticket that never loaded has no form to hold the text.
	const formShown =
		writing ||
		Boolean(link.ticket.data?.ticket) ||
		(link.view === "tickets" && !link.ticket.error);
	const drafting =
		(link.connectedAs !== null || link.view === "tickets") &&
		!joining.offered &&
		!link.unproven &&
		here !== null &&
		isUnsent(draft);
	const view =
		(drafting && formShown) || link.view === "tickets"
			? "tickets"
			: locked && !carded
				? "locked"
				: link.view;

	const hadTickets = useRef(false);
	useEffect(() => {
		if (view === "tickets") hadTickets.current = true;
	}, [view]);

	const first = useRef(here);
	const [moved, setMoved] = useState(false);
	useEffect(() => {
		if (first.current !== here) setMoved(true);
	}, [here]);

	const plansLink = plansHref ? (
		<PortalLink
			href={plansHref}
			screen="support_plans"
			onClick={onPlans}
			className="underline hover:no-underline"
		>
			See support plans
		</PortalLink>
	) : null;
	const cover = link.status?.available === true ? link.cover : undefined;
	const portalCard = (
		<TicketsCard
			access={access}
			cover={cover}
			plansLink={plansLink}
			note="Tickets are raised in the PatchMon portal."
		>
			<PortalButton href={raiseHref} screen="raise_request" primary>
				Raise a request
			</PortalButton>
		</TicketsCard>
	);

	const ticketGone = link.ticket.error?.response?.status === 404;
	useEffect(() => {
		if (reference && isUnsent(readDraft(draftId))) {
			writeDraft(draftId, { gone: ticketGone });
		}
	}, [reference, ticketGone, draftId]);

	const withNotice = (page) => (
		<>
			{link.settled && (
				<UnsentNotice
					userId={link.userId}
					hint={
						joining.offered
							? KEPT_HERE
							: link.view === "browser_unknown"
								? COPY_FIRST
								: undefined
					}
					isOpen={(id) =>
						(drafting && id === draftId && formShown) ||
						(joining.draftShown && id === joining.draftId)
					}
					hasForm={(id, { meta, gone }) =>
						joining.canOpen(id) ||
						(id !== draftId &&
							gone !== true &&
							link.view === "tickets" &&
							meta.connectedAs === link.connectedAs &&
							(Boolean(meta.reference) || !locked))
					}
				/>
			)}
			{page}
		</>
	);

	if (joining.offered) {
		return withNotice(
			<FirstTicket
				joining={joining}
				view={link.view}
				focus={hadTickets.current}
				moved={moved}
				access={access}
				cover={cover}
				plansLink={plansLink}
				raiseHref={raiseHref}
				writing={writing}
			/>,
		);
	}
	if (view === "locked") return withNotice(lockedCard);
	if (Object.hasOwn(CONNECT_PANELS, view)) {
		const { title, text, connectText } = CONNECT_PANELS[view];
		return withNotice(
			<>
				{portalCard}
				<Panel title={title} text={text}>
					<ConnectAccount
						returnPath={SUPPORT_PATH}
						purpose={PURPOSE}
						text={connectText}
					/>
				</Panel>
			</>,
		);
	}
	if (carded) {
		return withNotice(
			<>
				{locked ? lockedCard : portalCard}
				<BrowserProof
					view={view}
					mainUrl={link.status?.me?.main_url}
					what="tickets"
					focus={hadTickets.current}
					returnPath={SUPPORT_PATH}
				/>
			</>,
		);
	}
	if (view === "copied") {
		return withNotice(
			<>
				{portalCard}
				<Panel title="This server cannot connect" text={COPIED_TEXT} />
			</>,
		);
	}
	if (view !== "tickets") return withNotice(portalCard);

	const composing = writing && (!locked || drafting);
	const go = (next, options) => setParams(next, options);
	const refresh = () =>
		queryClient.invalidateQueries({
			queryKey: [...ACCOUNT_LINK_QUERY_KEY, link.userId, "tickets"],
		});
	const meta = { userId: link.userId, connectedAs: link.connectedAs };
	const sender = {
		userId: link.userId,
		userChanged: () => link.userChanged(),
		confirmOwner: link.confirmOwner,
		recheck: link.recheck,
		browserLost: link.browserLost,
		refresh,
		onSent: ({ ticket, support }) => {
			toast.success(`Ticket ${ticket.reference} sent`);
			if (coverUsage(support).kind !== "unknown") {
				queryClient.setQueryData(
					supportCoverQuery(link.userId).queryKey,
					support,
				);
			}
			refresh();
		},
		onAway: (unsure) =>
			toast.error(
				`${unsure ? "PatchMon could not confirm that your ticket was sent" : "Your ticket was not sent"}. The text is kept on the Support page, under New ticket.`,
			),
	};

	return withNotice(
		<>
			{locked ? (
				lockedCard
			) : (
				<TicketsCard access={access} cover={cover} plansLink={plansLink}>
					{!writing && (
						<Link
							to={{ search: "?new=1" }}
							className="btn-primary inline-flex min-h-[44px] w-fit items-center"
						>
							New ticket
						</Link>
					)}
					<PortalButton href={portalHref}>Open in portal</PortalButton>
				</TicketsCard>
			)}
			{composing && (
				<NewTicket
					key={draftId}
					draftId={draftId}
					meta={meta}
					sender={sender}
					cover={cover?.data}
					plansLink={plansLink}
					portalHref={raiseHref}
					onViewed={({ ticket }) =>
						go({ ticket: ticket.reference }, { replace: true })
					}
					focus={moved}
				/>
			)}
			{reference && (
				<TicketDetail
					key={draftId}
					draftId={draftId}
					link={link}
					canRaise={!locked}
					reference={reference}
					portalHref={portalHref}
					drafting={drafting}
					focus={moved}
				/>
			)}
			{(!here ||
				(writing && !composing) ||
				(writing && !draft.sending && mustLookFirst(draft.attempt))) && (
				<TicketList
					list={link.list}
					state={state}
					page={page}
					focus={moved && !here}
					onState={(next) =>
						go({
							...(composing && { new: "1" }),
							...(next === "all" && { state: "all" }),
						})
					}
					onPage={(next) =>
						go({
							...(composing && { new: "1" }),
							...(state === "all" && { state }),
							...(next > 1 && { page: String(next) }),
						})
					}
				/>
			)}
		</>,
	);
};

export default SupportTickets;
