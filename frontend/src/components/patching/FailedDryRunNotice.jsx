import { AlertTriangle, CheckSquare, Square } from "lucide-react";

const MAX_NAMED = 5;

const targetName = (t) => t.friendly_name || t.hostname || t.hostId;

export default function FailedDryRunNotice({ targets, leftOut, total }) {
	if (!targets.length) return null;
	const names = targets.map(targetName);
	const more = names.length - MAX_NAMED;
	const one = targets.length === 1;
	return (
		<div
			role="status"
			className="flex items-start gap-2 p-3 rounded-lg bg-warning-50 dark:bg-warning-900/30 border border-warning-200 dark:border-warning-700"
		>
			<AlertTriangle className="h-4 w-4 text-warning-600 dark:text-warning-400 mt-0.5 shrink-0" />
			<p className="text-sm text-warning-800 dark:text-warning-200 min-w-0 break-words">
				<strong>
					{targets.length} of {total} {total === 1 ? "host" : "hosts"} did not
					pass the dry run:
				</strong>{" "}
				{names.slice(0, MAX_NAMED).join(", ")}
				{more > 0 ? ` and ${more} more` : ""}.{" "}
				{leftOut === 0
					? `You chose to patch ${one ? "it" : "them"} anyway.`
					: leftOut === targets.length
						? `${one ? "It is" : "They are"} left out unless you tick ${one ? "it" : "them"} below.`
						: `${leftOut} ${leftOut === 1 ? "is" : "are"} left out.`}
			</p>
		</div>
	);
}

export const PatchAnywayRow = ({
	hostLabel,
	reason,
	checked,
	onToggle,
	disabled,
}) => (
	<div className="border-b border-warning-200 dark:border-warning-700 bg-warning-50 dark:bg-warning-900/30 px-4 py-2 space-y-1">
		{reason && (
			<p className="text-xs text-warning-800 dark:text-warning-200 break-words">
				{reason}
			</p>
		)}
		<button
			type="button"
			aria-pressed={checked}
			onClick={onToggle}
			disabled={disabled}
			className="inline-flex items-center gap-2 text-left text-sm font-medium text-secondary-900 dark:text-white min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
		>
			{checked ? (
				<CheckSquare className="h-4 w-4 shrink-0 text-primary-600" />
			) : (
				<Square className="h-4 w-4 shrink-0 text-secondary-400" />
			)}
			Patch {hostLabel} anyway
		</button>
	</div>
);
