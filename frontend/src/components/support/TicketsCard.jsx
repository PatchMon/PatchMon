import { LifeBuoy, Lock } from "lucide-react";
import { formatBillingDate } from "../../utils/accountLink";
import { formatDate } from "../../utils/api";
import { coverUsage } from "../../utils/supportTickets";

const isUnlimited = (access, cover) =>
	cover?.unlimited === true || /unlimited/i.test(access.text);

const planText = (access, cover, usage) => {
	if (usage.kind === "limited") {
		return `${usage.allowed} support tickets a year${cover.best_effort === true ? ", best effort" : ""}`;
	}
	if (usage.kind === "unlimited" && !/unlimited/i.test(access.text)) {
		return "Unlimited support tickets";
	}
	return access.text;
};

const usageText = (usage) => {
	if (usage.kind === "limited") {
		return `${usage.used} of ${usage.allowed} tickets used this licence year.${usage.over ? " You can still raise more." : ""}`;
	}
	return usage.kind === "unlimited"
		? `${usage.used} raised this licence year.`
		: "The number of tickets used cannot be shown at the moment.";
};

const Usage = ({ cover, usage, plansLink }) => {
	const from = formatBillingDate(cover?.period_start);
	const to = formatBillingDate(cover?.period_end);
	const known = usage.kind !== "unknown";
	return (
		<>
			<p>
				{usageText(usage)} {usage.over && plansLink}
			</p>
			{known && from && to && (
				<p>
					Licence year: {from} to {to}.
				</p>
			)}
			{known && cover.stale && cover.as_of && (
				<p>As of {formatDate(cover.as_of)}.</p>
			)}
		</>
	);
};

export const TicketsCard = ({ access, cover, plansLink, note, children }) => {
	const usage = coverUsage(cover?.data);
	const showUsage =
		cover &&
		!cover.loading &&
		(usage.kind !== "unknown" || !isUnlimited(access, cover.data));
	return (
		<div className="card p-4 sm:p-6 flex flex-col gap-4">
			<h2 className="flex items-center gap-2 text-lg font-medium text-secondary-900 dark:text-white">
				<LifeBuoy
					className="h-5 w-5 text-primary-600 dark:text-primary-400"
					aria-hidden="true"
				/>
				Support tickets
			</h2>
			<div className="text-sm text-secondary-700 dark:text-secondary-200">
				<p className="font-medium">{planText(access, cover?.data, usage)}</p>
				{showUsage && (
					<Usage cover={cover.data} usage={usage} plansLink={plansLink} />
				)}
				{note && <p>{note}</p>}
			</div>
			{children && <div className="flex flex-wrap gap-2">{children}</div>}
		</div>
	);
};

export const LockedCard = ({
	text,
	title = "Support tickets",
	badge = "Locked",
	children,
}) => (
	<div
		data-testid="support-locked"
		className="card border border-dashed border-secondary-300 p-4 sm:p-6 flex flex-col gap-4 dark:border-secondary-500"
	>
		<div className="flex flex-wrap items-center gap-2">
			<h2 className="flex items-center gap-2 text-lg font-medium text-secondary-500 dark:text-secondary-300">
				<Lock className="h-5 w-5" aria-hidden="true" />
				{title}
			</h2>
			<span className="badge-secondary">{badge}</span>
		</div>
		<p className="text-sm text-secondary-700 dark:text-secondary-200">{text}</p>
		{children}
	</div>
);
