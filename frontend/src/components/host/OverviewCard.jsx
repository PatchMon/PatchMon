import { ChartCardHeader } from "../ui/CardLinkIcon";

export const Field = ({ label, title, className = "", children }) => (
	<div className={`min-w-0 ${className}`} title={title || undefined}>
		<div className="text-xs text-secondary-500 dark:text-white mb-0.5">
			{label}
		</div>
		<div className="text-sm font-medium text-secondary-900 dark:text-white">
			{children}
		</div>
	</div>
);

const OverviewCard = ({
	title,
	link,
	actions,
	className = "",
	bodyClassName = "",
	children,
}) => (
	<section
		aria-label={title}
		className={`card p-4 lg:py-3 min-w-0 flex flex-col ${className}`}
	>
		<ChartCardHeader title={title} link={link} compact>
			{actions}
		</ChartCardHeader>
		<div className={`flex-1 min-w-0 ${bodyClassName}`}>{children}</div>
	</section>
);

export default OverviewCard;
