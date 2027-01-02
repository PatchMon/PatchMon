import { useQueryClient } from "@tanstack/react-query";
import { Download, RefreshCw } from "lucide-react";
import { useId, useState } from "react";
import { useOpensSignedIn } from "../../contexts/PortalLinksContext";
import { useToast } from "../../contexts/ToastContext";
import { useDeadline } from "../../hooks/useDeadline";
import { useTicketSend } from "../../hooks/useTicketSend";
import { supportTicketQuery } from "../../queries/pageQueries";
import {
	errorCode,
	isBrowserCode,
	isTransferBusy,
	retryWaitMs,
} from "../../utils/accountLink";
import { formatDate, supportTicketsAPI } from "../../utils/api";
import { ACCOUNT_LINK_QUERY_KEY } from "../../utils/license";
import { saveBlob } from "../../utils/saveBlob";
import {
	fileSizeText,
	readErrorText,
	replyProblems,
	safeFileName,
	TRANSFER_BUSY_TEXT,
	ticketStatus,
} from "../../utils/supportTickets";
import { LicencePageError } from "../licence/LicencePageState";
import PortalButton from "../licence/PortalButton";
import ComposerForm, { describedBy, Field } from "./ComposerForm";
import { BackToTickets, ViewHeading } from "./TicketViewParts";

const EMPTY = { body: "", files: [] };

const Attachment = ({ reference, attachment, browserLost }) => {
	const [state, setState] = useState("idle");
	const [waitUntil, setWaitUntil] = useState(0);
	const waitMs = useDeadline(waitUntil);
	const name = safeFileName(attachment.name);
	const download = async () => {
		setState("loading");
		try {
			const { data } = await supportTicketsAPI.download(
				reference,
				attachment.id,
			);
			if (Number.isInteger(attachment.size) && data.size !== attachment.size) {
				throw new Error("The file is not complete");
			}
			saveBlob(data, name);
			setState("idle");
		} catch (error) {
			if (isBrowserCode(errorCode(error))) {
				setState("idle");
				browserLost(errorCode(error));
			} else if (isTransferBusy(error)) {
				setWaitUntil(Date.now() + retryWaitMs(error));
				setState("busy");
			} else {
				setState("failed");
			}
		}
	};
	return (
		<li className="flex flex-col items-start gap-1">
			<button
				type="button"
				onClick={download}
				disabled={state === "loading" || waitMs > 0}
				aria-label={`Download ${name}`}
				className="btn-outline inline-flex min-h-[44px] max-w-full items-center gap-2 text-left"
			>
				{state === "loading" ? (
					<RefreshCw
						className="h-4 w-4 flex-shrink-0 animate-spin"
						aria-hidden="true"
					/>
				) : (
					<Download className="h-4 w-4 flex-shrink-0" aria-hidden="true" />
				)}
				<span className="min-w-0 break-all">
					<bdi>{name}</bdi>
					{fileSizeText(attachment.size) &&
						` (${fileSizeText(attachment.size)})`}
				</span>
			</button>
			{state === "busy" && (
				<p
					role="alert"
					className="text-sm text-secondary-700 dark:text-secondary-200"
				>
					{TRANSFER_BUSY_TEXT}
				</p>
			)}
			{state === "failed" && (
				<p
					role="alert"
					className="text-sm text-danger-700 dark:text-danger-300"
				>
					The download failed. Nothing was saved. Try again, or open the ticket
					in the portal.
				</p>
			)}
		</li>
	);
};

const senderName = ({ from, author }) => {
	if (from === "you") return "You";
	return author || (from === "support" ? "PatchMon support" : "Unknown");
};

const Message = ({ reference, message, browserLost }) => (
	<li className="rounded-lg border border-secondary-200 p-3 sm:p-4 dark:border-secondary-600">
		<div className="flex flex-wrap items-center gap-2 text-sm">
			<span className="font-medium text-secondary-900 dark:text-white">
				<bdi>{senderName(message)}</bdi>
			</span>
			{message.from === "support" && (
				<span className="badge-primary">Support</span>
			)}
			{message.sent_at && (
				<time
					dateTime={message.sent_at}
					className="text-secondary-600 dark:text-secondary-300"
				>
					{formatDate(message.sent_at)}
				</time>
			)}
		</div>
		<p
			dir="auto"
			className="mt-2 whitespace-pre-wrap break-words text-sm text-secondary-900 dark:text-white"
		>
			{message.text}
		</p>
		{message.attachments?.length > 0 && (
			<ul className="mt-3 flex flex-col gap-2" aria-label="Attachments">
				{message.attachments.map((attachment) => (
					<Attachment
						key={attachment.id}
						reference={reference}
						attachment={attachment}
						browserLost={browserLost}
					/>
				))}
			</ul>
		)}
	</li>
);

const Reply = ({ draftId, meta, sender, reference, portalHref }) => {
	const id = useId();
	const composer = useTicketSend({
		draftId,
		empty: EMPTY,
		meta,
		validate: replyProblems,
		...sender,
		send: (form, options) => supportTicketsAPI.reply(reference, form, options),
		accepted: (data) => Boolean(data?.message?.id),
	});
	const { content, change, problems } = composer;
	return (
		<ComposerForm
			composer={composer}
			label="Reply"
			submitLabel="Send reply"
			text={content.body}
			what="reply"
			portalHref={portalHref}
			portalTicket={reference}
		>
			<Field id={`${id}-body`} label="Reply" problem={problems.body}>
				<textarea
					id={`${id}-body`}
					rows={5}
					value={content.body}
					onChange={(e) => change({ body: e.target.value })}
					aria-required="true"
					aria-invalid={Boolean(problems.body)}
					aria-describedby={describedBy(`${id}-body`, {
						problem: problems.body,
					})}
					className="input"
				/>
			</Field>
		</ComposerForm>
	);
};

const TicketButton = ({ reference, href }) => (
	<PortalButton href={href} screen="ticket" reference={reference}>
		Open in portal
	</PortalButton>
);

const NoReply = ({ status, canRaise, reference, portalHref }) => {
	const text = "text-sm text-secondary-700 dark:text-secondary-200";
	// The other ticket may be one this person cannot see, so nothing here leads to it.
	if (status === "merged") {
		return <p className={text}>Support joined this to another ticket.</p>;
	}
	if (status === "closed") {
		return (
			<p className={text}>
				This ticket is closed.
				{canRaise && " If you still need help, raise a new ticket."}
			</p>
		);
	}
	return (
		<div className="flex flex-col gap-3">
			<p className={text}>
				You cannot reply to this ticket here. Open it in the portal.
			</p>
			<TicketButton reference={reference} href={portalHref} />
		</div>
	);
};

const Loaded = ({
	link,
	data,
	draftId,
	reference,
	portalHref,
	focus,
	drafting,
	canRaise,
}) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const { ticket, messages } = data;
	const status = ticketStatus(ticket.status);
	const { queryKey } = supportTicketQuery(
		link.userId,
		link.connectedAs,
		reference,
	);
	const replying = ticket.can_reply === true || drafting;
	const signedIn = useOpensSignedIn("ticket");
	const refresh = () => queryClient.invalidateQueries({ queryKey });
	const meta = {
		userId: link.userId,
		connectedAs: link.connectedAs,
		reference,
	};
	const sender = {
		userId: link.userId,
		userChanged: () => link.userChanged(),
		confirmOwner: link.confirmOwner,
		recheck: link.recheck,
		browserLost: link.browserLost,
		refresh,
		onSent: ({ message }) => {
			toast.success("Reply sent");
			queryClient.setQueryData(queryKey, (old) =>
				!old?.messages || old.messages.some((m) => m.id === message.id)
					? old
					: { ...old, messages: [...old.messages, message] },
			);
			refresh();
			queryClient.invalidateQueries({
				queryKey: [...ACCOUNT_LINK_QUERY_KEY, link.userId, "tickets"],
			});
		},
		onAway: (unsure) =>
			toast.error(
				`${unsure ? `PatchMon could not confirm that your reply to ticket ${reference} was sent` : `Your reply to ticket ${reference} was not sent`}. The text is kept on the Support page.`,
			),
	};
	return (
		<>
			<div className="flex flex-col gap-2">
				<ViewHeading focus={focus}>
					<bdi>{ticket.subject || reference}</bdi>
				</ViewHeading>
				<div className="flex flex-wrap items-center gap-2 text-sm text-secondary-600 dark:text-secondary-300">
					<span className={status.className}>{status.label}</span>
					<span>{reference}</span>
					{ticket.created_at && (
						<span>Raised {formatDate(ticket.created_at)}</span>
					)}
				</div>
				{signedIn && (replying || ticket.status === "closed") && (
					<TicketButton reference={reference} href={portalHref} />
				)}
			</div>
			{messages?.length > 0 && (
				<ol className="flex flex-col gap-3" aria-label="Messages">
					{messages.map((message) => (
						<Message
							key={message.id}
							reference={reference}
							message={message}
							browserLost={link.browserLost}
						/>
					))}
				</ol>
			)}
			{replying ? (
				<Reply
					draftId={draftId}
					meta={meta}
					sender={sender}
					reference={reference}
					portalHref={portalHref}
				/>
			) : (
				<NoReply
					status={ticket.status}
					canRaise={canRaise}
					reference={reference}
					portalHref={portalHref}
				/>
			)}
		</>
	);
};

const TicketDetail = ({
	link,
	draftId,
	reference,
	portalHref,
	focus,
	drafting,
	canRaise,
}) => {
	const { error, isFetching, waitMs, refetch } = link.ticket;
	const gone = error?.response?.status === 404;
	const latest = link.ticket.data?.ticket && !gone ? link.ticket.data : null;
	const [kept, setKept] = useState(latest);
	if (latest && latest !== kept) setKept(latest);
	const data = latest ?? (drafting ? kept : null);
	return (
		<section
			className="card p-4 sm:p-6 flex flex-col gap-4"
			aria-busy={isFetching}
		>
			<BackToTickets />
			{error && !isFetching && (
				<LicencePageError
					title={
						data
							? "This ticket may not be up to date"
							: "This ticket could not be loaded"
					}
					message={readErrorText(error)}
					onRetry={gone ? undefined : () => refetch()}
					retryDisabled={waitMs > 0}
				/>
			)}
			{data && (
				<Loaded
					link={link}
					data={data}
					draftId={draftId}
					reference={reference}
					portalHref={portalHref}
					focus={focus}
					drafting={drafting}
					canRaise={canRaise}
				/>
			)}
			{!data && isFetching && (
				<div role="status" className="page-fallback-delayed">
					<RefreshCw
						className="h-6 w-6 animate-spin text-primary-600"
						aria-hidden="true"
					/>
					<span className="sr-only">Loading the ticket</span>
				</div>
			)}
		</section>
	);
};

export default TicketDetail;
