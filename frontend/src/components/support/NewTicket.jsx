import { useId } from "react";
import { useDraft, useTicketSend } from "../../hooks/useTicketSend";
import { supportTicketsAPI } from "../../utils/api";
import {
	coverUsage,
	IMPACTS,
	isTicketReference,
	ticketProblems,
} from "../../utils/supportTickets";
import { writeDraft } from "../../utils/ticketDrafts";
import ComposerForm, { describedBy, Field } from "./ComposerForm";
import { BackToTickets, ViewHeading } from "./TicketViewParts";

const EMPTY = { subject: "", description: "", impact: "", files: [] };

const OverAllowance = ({ cover, plansLink }) => {
	const usage = coverUsage(cover);
	if (usage.kind !== "limited" || !usage.reached) return null;
	return (
		<p className="text-sm text-secondary-700 dark:text-secondary-200">
			You've used {usage.used} of {usage.allowed} tickets this year. You can
			still send this one. {plansLink}
		</p>
	);
};

const NewTicket = ({
	draftId,
	meta,
	sender,
	cover,
	plansLink,
	portalHref,
	onViewed,
	onHold,
	focus,
}) => {
	const id = useId();
	const composer = useTicketSend({
		draftId,
		empty: EMPTY,
		meta,
		validate: ticketProblems,
		...sender,
		send: supportTicketsAPI.create,
		accepted: (data) => isTicketReference(data?.ticket?.reference),
		onViewed,
	});
	const { content, change, problems } = composer;
	const { notSent } = useDraft(draftId);
	const hold = () => {
		const found = ticketProblems(content);
		writeDraft(draftId, { problems: found });
		if (Object.keys(found).length === 0) onHold();
	};
	return (
		<section className="card p-4 sm:p-6 flex flex-col gap-4">
			<BackToTickets />
			<ViewHeading focus={focus}>New ticket</ViewHeading>
			<OverAllowance cover={cover} plansLink={plansLink} />
			{onHold && (
				<p className="text-sm text-secondary-700 dark:text-secondary-200">
					Write your ticket first and press Continue. PatchMon then checks that
					it's you, and sends the ticket when you enter your code.
				</p>
			)}
			{notSent && !onHold && !composer.sending && !composer.error && (
				<p
					role="status"
					className="text-sm font-medium text-secondary-900 dark:text-white"
				>
					Your ticket has not been sent yet. Press Send ticket.
				</p>
			)}
			<ComposerForm
				composer={onHold ? { ...composer, submit: hold } : composer}
				label="New ticket"
				submitLabel={onHold ? "Continue" : "Send ticket"}
				text={`${content.subject}\n\n${content.description}`}
				what="ticket"
				portalHref={portalHref}
			>
				<Field id={`${id}-subject`} label="Subject" problem={problems.subject}>
					<input
						id={`${id}-subject`}
						type="text"
						value={content.subject}
						onChange={(e) => change({ subject: e.target.value })}
						aria-required="true"
						aria-invalid={Boolean(problems.subject)}
						aria-describedby={describedBy(`${id}-subject`, {
							problem: problems.subject,
						})}
						className="input min-h-[44px]"
					/>
				</Field>
				<Field
					id={`${id}-description`}
					label="Description"
					hint="Do not include passwords or keys."
					problem={problems.description}
				>
					<textarea
						id={`${id}-description`}
						rows={8}
						value={content.description}
						onChange={(e) => change({ description: e.target.value })}
						aria-required="true"
						aria-invalid={Boolean(problems.description)}
						aria-describedby={describedBy(`${id}-description`, {
							hint: true,
							problem: problems.description,
						})}
						className="input"
					/>
				</Field>
				<Field
					id={`${id}-impact`}
					label="Who is affected? (optional)"
					problem={problems.impact}
				>
					<select
						id={`${id}-impact`}
						value={content.impact}
						onChange={(e) => change({ impact: e.target.value })}
						aria-invalid={Boolean(problems.impact)}
						aria-describedby={describedBy(`${id}-impact`, {
							problem: problems.impact,
						})}
						className="input min-h-[44px]"
					>
						<option value="">Not set</option>
						{IMPACTS.map(({ value, label }) => (
							<option key={value} value={value}>
								{label}
							</option>
						))}
					</select>
				</Field>
			</ComposerForm>
		</section>
	);
};

export default NewTicket;
