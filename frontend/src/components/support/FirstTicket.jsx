import { RefreshCw } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useDeadline } from "../../hooks/useDeadline";
import { LEAVE_LABELS } from "../../hooks/useLeaveUnsent";
import { CODE_LENGTH, clockText, codeDigits } from "../../utils/firstTicket";
import { formatLicenceDate } from "../../utils/licenceDisplay";
import { SUPPORT_PATH } from "../../utils/supportTickets";
import ConnectAccount from "../licence/ConnectAccount";
import Panel from "../licence/Panel";
import PortalButton from "../licence/PortalButton";
import { useUnsavedChangesGuard } from "../policies/useUnsavedChangesGuard";
import NewTicket from "./NewTicket";
import { TicketsCard } from "./TicketsCard";

const TEXT = "break-words text-sm text-secondary-700 dark:text-secondary-200";
const ACCOUNT_ADDRESS = "the email address of your PatchMon account";

const OFFER_TITLE = {
	add_tickets: "Add your tickets",
	browser_unknown: "Show that it's you",
	reconnect: "Show that it's you",
};

const Spinner = () => (
	<RefreshCw className="h-4 w-4 animate-spin" aria-hidden="true" />
);

const Failure = ({ failure }) =>
	failure && (
		<div
			role="alert"
			className="rounded-md border border-danger-200 bg-danger-50 p-3 text-sm text-danger-700 dark:border-danger-700 dark:bg-danger-900/30 dark:text-danger-300"
		>
			<p>{failure.text}</p>
			{failure.toProfile && (
				<Link
					to="/settings/profile"
					className="inline-flex min-h-[44px] items-center font-medium underline"
				>
					Open your profile
				</Link>
			)}
		</div>
	);

const SendCode = ({ joining, waitMs, primary, children }) => {
	const pausedMs = useDeadline(joining.sendFailure?.until ?? 0);
	return (
		<>
			<Failure failure={joining.sendFailure} />
			<button
				type="button"
				onClick={joining.sendCode}
				disabled={joining.busy !== null || waitMs > 0 || pausedMs > 0}
				className={`${primary ? "btn-primary" : "btn-outline"} inline-flex min-h-[44px] w-fit items-center gap-2`}
			>
				{joining.busy === "send" && <Spinner />}
				{children}
			</button>
		</>
	);
};

const CodeForm = ({ joining, waitMs }) => {
	const id = useId();
	const input = useRef(null);
	const [code, setCode] = useState("");
	const [short, setShort] = useState(false);
	const { busy, held, acted } = joining;
	const focusFirst = useRef(acted);
	useEffect(() => {
		if (focusFirst.current) input.current?.focus();
	}, []);
	const submit = async (event) => {
		event.preventDefault();
		if (busy !== null || waitMs > 0) return;
		if (code.length !== CODE_LENGTH) {
			setShort(true);
			input.current?.focus();
			return;
		}
		if (await joining.confirm(code)) return;
		setCode("");
		input.current?.focus();
	};
	return (
		<form
			onSubmit={submit}
			noValidate
			aria-label="Code"
			className="flex flex-col gap-3"
		>
			<div className="flex flex-col gap-1">
				<label htmlFor={id} className="label">
					Code from the email
				</label>
				<input
					ref={input}
					id={id}
					type="text"
					inputMode="numeric"
					autoComplete="one-time-code"
					spellCheck={false}
					value={code}
					onChange={(event) => {
						setCode(codeDigits(event.target.value));
						setShort(false);
					}}
					readOnly={busy !== null}
					aria-required="true"
					aria-invalid={short}
					aria-describedby={short ? `${id}-problem` : undefined}
					className="input min-h-[44px] max-w-[12rem] font-mono text-lg tracking-widest"
				/>
				{short && (
					<p
						id={`${id}-problem`}
						role="alert"
						className="text-sm text-danger-700 dark:text-danger-300"
					>
						Enter the 6 digits from the email.
					</p>
				)}
			</div>
			<button
				type="submit"
				disabled={busy !== null || waitMs > 0}
				className="btn-primary inline-flex min-h-[44px] w-fit items-center gap-2"
			>
				{busy === "confirm" && <Spinner />}
				{held ? "Confirm and send ticket" : "Confirm"}
			</button>
		</form>
	);
};

const HeldTicket = ({ joining }) => (
	<div className={`flex flex-col items-start gap-1 ${TEXT}`}>
		<p>
			Your ticket has not been sent yet. It is kept in this browser tab only,
			and goes out as soon as PatchMon knows that it's you.
		</p>
		<button
			type="button"
			onClick={joining.change}
			disabled={joining.busy !== null}
			className="inline-flex min-h-[44px] items-center font-medium text-primary-600 underline dark:text-primary-400"
		>
			Change the ticket
		</button>
	</div>
);

const codeText = ({ sentTo, enrolment }) => {
	const at = clockText(enrolment.expires_at);
	return Date.parse(enrolment.expires_at) < Date.now()
		? `The last code we sent stopped working at ${at}. Ask for a new one below.`
		: `We sent a 6-digit code to ${sentTo ?? ACCOUNT_ADDRESS}. It works until ${at}. If it has not arrived, look in your spam folder too.`;
};

const usableEmail = (email) =>
	email && !email.toLowerCase().endsWith("@discord.local")
		? email
		: ACCOUNT_ADDRESS;

const Card = ({ joining, view, focus }) => {
	const { user } = useAuth();
	const { stage, failure, held, busy, acted } = joining;
	const waitMs = useDeadline(failure?.until ?? 0);
	useDeadline(Date.parse(joining.enrolment?.expires_at) || 0);
	const panel = { focus: (acted && stage !== "code") || focus };
	const portal = joining.canConnect && stage !== "linked" && (
		<div className="flex flex-col gap-3 border-t border-secondary-200 pt-4 dark:border-secondary-600">
			<ConnectAccount
				returnPath={SUPPORT_PATH}
				text="Do you have an account in the PatchMon portal? Then you can sign in there instead of using a code. You come straight back to this page."
				label="Continue to the portal"
			/>
		</div>
	);

	if (stage === "linked") {
		return (
			<Panel
				key={stage}
				{...panel}
				title="Your code was right"
				text={
					busy
						? "Opening your tickets."
						: "Your tickets could not be opened yet. Try again."
				}
			>
				<button
					type="button"
					onClick={joining.retryStatus}
					disabled={busy !== null}
					className="btn-outline inline-flex min-h-[44px] w-fit items-center gap-2"
				>
					{busy && <Spinner />}
					Try again
				</button>
			</Panel>
		);
	}
	if (stage === "denied") {
		return (
			<Panel key={stage} {...panel} title="A code cannot be used">
				<Failure failure={failure} />
				{portal}
			</Panel>
		);
	}
	if (stage === "waiting") {
		return (
			<Panel
				key={stage}
				{...panel}
				title="Waiting for your company's main contact"
				text={`Your code was right. Your company's main contact has to agree before you can raise tickets here, and has been asked by email. They can answer in the PatchMon portal until ${formatLicenceDate(joining.enrolment.expires_at)}.`}
			>
				<p className={TEXT}>
					If they approve, you get an email. Come back to this page then and ask
					for a new code: that one lets you in. A code from before they approve
					does not. This page does not change by itself.
				</p>
				<Failure failure={failure} />
				<SendCode joining={joining} waitMs={waitMs}>
					Send me a new code
				</SendCode>
				{portal}
			</Panel>
		);
	}
	if (stage === "code") {
		return (
			<Panel
				key={stage}
				{...panel}
				title="Enter your code"
				text={codeText(joining)}
			>
				{held && <HeldTicket joining={joining} />}
				<Failure failure={failure} />
				{!failure?.codeOver && <CodeForm joining={joining} waitMs={waitMs} />}
				<SendCode joining={joining} waitMs={waitMs} primary={failure?.codeOver}>
					Send me a new code
				</SendCode>
				<p className={TEXT}>A new code replaces the one before it.</p>
				{portal}
			</Panel>
		);
	}
	return (
		<Panel
			key={stage}
			{...panel}
			title={OFFER_TITLE[view] ?? "Raise tickets here"}
			text={`To raise and follow support tickets here, show once in this browser that it's you. We email a code to ${usableEmail(user?.email)}. PatchMon then remembers this browser for 180 days. On a shared computer, use a private window.`}
		>
			{held && <HeldTicket joining={joining} />}
			<Failure failure={failure} />
			<SendCode joining={joining} waitMs={waitMs} primary>
				Email me a code
			</SendCode>
			{portal}
		</Panel>
	);
};

const FirstTicket = ({
	joining,
	view,
	focus,
	moved,
	access,
	cover,
	plansLink,
	raiseHref,
	writing,
}) => {
	useUnsavedChangesGuard(
		joining.held,
		"Your ticket has not been sent.",
		LEAVE_LABELS,
	);
	return (
		<>
			<TicketsCard access={access} cover={cover} plansLink={plansLink}>
				{!writing && !joining.waiting && (
					<Link
						to={{ search: "?new=1" }}
						className="btn-primary inline-flex min-h-[44px] w-fit items-center"
					>
						New ticket
					</Link>
				)}
				<PortalButton href={raiseHref} screen="raise_request">
					Raise a request
				</PortalButton>
			</TicketsCard>
			{!joining.loading &&
				(joining.formShown ? (
					<NewTicket
						key={joining.draftId}
						draftId={joining.draftId}
						meta={joining.meta}
						sender={{}}
						onHold={joining.hold}
						cover={cover?.data}
						plansLink={plansLink}
						portalHref={raiseHref}
						focus={moved}
					/>
				) : (
					<Card joining={joining} view={view} focus={focus} />
				))}
		</>
	);
};

export default FirstTicket;
