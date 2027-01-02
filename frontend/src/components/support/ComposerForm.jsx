import { Copy, Paperclip, RefreshCw, X } from "lucide-react";
import { useEffect, useId, useRef } from "react";
import { useToast } from "../../contexts/ToastContext";
import { LEAVE_LABELS } from "../../hooks/useLeaveUnsent";
import { errorCode } from "../../utils/accountLink";
import { copyText } from "../../utils/clipboard";
import {
	fileSizeText,
	filesProblem,
	safeFileName,
	sendErrorText,
} from "../../utils/supportTickets";
import PortalButton from "../licence/PortalButton";
import { useUnsavedChangesGuard } from "../policies/useUnsavedChangesGuard";

export const Field = ({ id, label, hint, problem, children }) => (
	<div className="flex flex-col gap-1">
		<label htmlFor={id} className="label">
			{label}
		</label>
		{children}
		{hint && (
			<p
				id={`${id}-hint`}
				className="text-xs text-secondary-600 dark:text-secondary-300"
			>
				{hint}
			</p>
		)}
		{problem && (
			<p
				id={`${id}-problem`}
				className="text-sm text-danger-700 dark:text-danger-300"
			>
				{problem}
			</p>
		)}
	</div>
);

export const describedBy = (id, { hint, problem }) =>
	[hint && `${id}-hint`, problem && `${id}-problem`]
		.filter(Boolean)
		.join(" ") || undefined;

const Files = ({ files, problem, onChange }) => {
	const id = useId();
	const input = useRef(null);
	const remove = (index) => onChange(files.filter((_, i) => i !== index));
	const shown = problem ?? filesProblem(files);
	return (
		<div className="flex flex-col gap-2">
			<button
				type="button"
				onClick={() => input.current?.click()}
				aria-describedby={describedBy(id, { hint: true, problem: shown })}
				data-problem={shown ? "true" : undefined}
				className="btn-outline inline-flex min-h-[44px] w-fit items-center gap-2"
			>
				<Paperclip className="h-4 w-4" aria-hidden="true" />
				Attach files
			</button>
			<input
				ref={input}
				type="file"
				multiple
				className="hidden"
				data-testid="ticket-files"
				onChange={(event) => {
					onChange([...files, ...event.target.files]);
					event.target.value = "";
				}}
			/>
			<p
				id={`${id}-hint`}
				className="text-xs text-secondary-600 dark:text-secondary-300"
			>
				Up to 10 files, 20 MB each and 25 MB in total.
			</p>
			{files.length > 0 && (
				<ul className="flex flex-col gap-1">
					{files.map((file, index) => {
						const name = safeFileName(file.name);
						return (
							<li
								// biome-ignore lint/suspicious/noArrayIndexKey: the same file can be attached twice
								key={`${index}-${file.name}`}
								className="flex items-center gap-2 text-sm text-secondary-900 dark:text-white"
							>
								<span className="min-w-0 break-all">
									<bdi>{name}</bdi>{" "}
									<span className="text-secondary-600 dark:text-secondary-300">
										({fileSizeText(file.size)})
									</span>
								</span>
								<button
									type="button"
									onClick={() => remove(index)}
									aria-label={`Remove ${name}`}
									className="inline-flex min-h-[44px] min-w-[44px] flex-shrink-0 items-center justify-center rounded text-secondary-600 hover:text-danger-600 dark:text-secondary-300 dark:hover:text-danger-400"
								>
									<X className="h-4 w-4" aria-hidden="true" />
								</button>
							</li>
						);
					})}
				</ul>
			)}
			{shown && (
				<p
					id={`${id}-problem`}
					role="alert"
					className="text-sm text-danger-700 dark:text-danger-300"
				>
					{shown}
				</p>
			)}
		</div>
	);
};

const Progress = ({ value }) => {
	const waiting = value === 1 || value === null;
	const percent = Math.floor((value ?? 0) * 100);
	return (
		<div className="flex flex-col gap-1">
			<p
				role="status"
				className="text-sm text-secondary-700 dark:text-secondary-200"
			>
				{waiting ? "Waiting for the portal to confirm" : "Sending"}
			</p>
			<progress
				aria-label="Upload"
				max={100}
				value={waiting ? 100 : percent}
				className="h-2 w-full appearance-none overflow-hidden rounded-full border-0 bg-secondary-200 dark:bg-secondary-600 [&::-moz-progress-bar]:bg-primary-600 [&::-webkit-progress-bar]:bg-secondary-200 dark:[&::-webkit-progress-bar]:bg-secondary-600 [&::-webkit-progress-value]:bg-primary-600"
			/>
			{!waiting && (
				<p className="text-xs text-secondary-600 dark:text-secondary-300">
					{percent}%
				</p>
			)}
		</div>
	);
};

const Failure = ({ composer, what, text, portalHref, portalTicket }) => {
	const toast = useToast();
	const { error, unsure, lookFirst, submit } = composer;
	const copy = async () => {
		if (await copyText(text)) toast.success("Text copied");
		else toast.error("The text could not be copied");
	};
	return (
		<div className="flex flex-col gap-3 rounded-md border border-danger-200 bg-danger-50 p-3 dark:border-danger-700 dark:bg-danger-900/30">
			<p role="alert" className="text-sm text-danger-700 dark:text-danger-300">
				{sendErrorText(error, what, unsure)}
			</p>
			<div className="flex flex-wrap gap-2">
				{lookFirst && (
					<button
						type="button"
						onClick={() => submit({ asNew: true })}
						className="btn-outline min-h-[44px]"
					>
						Send as a new {what}
					</button>
				)}
				<button
					type="button"
					onClick={copy}
					className="btn-outline inline-flex min-h-[44px] items-center gap-2"
				>
					<Copy className="h-4 w-4" aria-hidden="true" />
					Copy text
				</button>
				<PortalButton
					href={portalHref}
					screen={portalTicket ? "ticket" : "raise_request"}
					reference={portalTicket}
				>
					Open in portal
				</PortalButton>
			</div>
		</div>
	);
};

const toFirstProblem = (form) =>
	requestAnimationFrame(() =>
		form.current
			?.querySelector('[aria-invalid="true"], [data-problem="true"]')
			?.focus(),
	);

const ComposerForm = ({
	composer,
	what,
	label,
	submitLabel,
	text,
	portalHref,
	portalTicket,
	children,
}) => {
	const form = useRef(null);
	const {
		content,
		change,
		problems,
		sending,
		progress,
		error,
		lookFirst,
		unsure,
		waitMs,
		dirty,
	} = composer;
	useUnsavedChangesGuard(
		dirty && !sending,
		unsure
			? `PatchMon could not confirm that your ${what} was sent.`
			: `Your ${what} has not been sent.`,
		LEAVE_LABELS,
	);

	const fieldsRefused = errorCode(error) === "validation_failed";
	useEffect(() => {
		if (!fieldsRefused || sending) return undefined;
		const frame = toFirstProblem(form);
		return () => cancelAnimationFrame(frame);
	}, [fieldsRefused, sending]);

	const failure = error && !sending && (
		<Failure
			composer={composer}
			what={what}
			text={text}
			portalHref={portalHref}
			portalTicket={portalTicket}
		/>
	);

	return (
		<form
			ref={form}
			onSubmit={(event) => {
				event.preventDefault();
				composer.submit();
				toFirstProblem(form);
			}}
			noValidate
			aria-label={label}
			className="flex flex-col gap-4"
		>
			{fieldsRefused && failure}
			<fieldset disabled={sending} className="flex min-w-0 flex-col gap-4">
				{children}
				<Files
					files={content.files}
					problem={problems.files}
					onChange={(files) => change({ files })}
				/>
			</fieldset>
			{sending && <Progress value={progress} />}
			{!fieldsRefused && failure}
			{!lookFirst && (
				<button
					type="submit"
					disabled={sending || waitMs > 0}
					className="btn-primary inline-flex min-h-[44px] w-fit items-center gap-2"
				>
					{sending && (
						<RefreshCw className="h-4 w-4 animate-spin" aria-hidden="true" />
					)}
					{error && !sending ? "Try again" : submitLabel}
				</button>
			)}
		</form>
	);
};

export default ComposerForm;
