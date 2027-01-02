import { ArrowUpRight } from "lucide-react";
import { Link } from "react-router-dom";
import Tooltip from "./Tooltip";

const ICON_LINK_CLASS =
	"inline-flex flex-shrink-0 items-center justify-center h-11 w-11 sm:h-8 sm:w-8 -my-2 -mr-2 sm:-my-1 sm:-mr-1 rounded-lg text-secondary-500 hover:text-primary-700 hover:bg-secondary-100 dark:text-secondary-300 dark:hover:text-primary-300 dark:hover:bg-secondary-700/60 transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-500";

const CardLinkIcon = ({
	to,
	state,
	onClick,
	label,
	icon: Icon = ArrowUpRight,
	buttonRef,
}) => {
	const icon = <Icon className="h-4 w-4" aria-hidden="true" />;
	return (
		<Tooltip content={label} side="bottom" variant="label">
			{onClick ? (
				<button
					ref={buttonRef}
					type="button"
					onClick={onClick}
					aria-label={label}
					className={ICON_LINK_CLASS}
				>
					{icon}
				</button>
			) : (
				<Link
					to={to}
					state={state}
					aria-label={label}
					className={ICON_LINK_CLASS}
				>
					{icon}
				</Link>
			)}
		</Tooltip>
	);
};

export const ChartCardHeader = ({ title, children, link, compact = false }) => (
	<div
		className={`flex items-start justify-between gap-2 flex-shrink-0 ${compact ? "mb-2" : "mb-4"}`}
	>
		<h3 className="min-w-0 text-lg font-medium text-secondary-900 dark:text-white">
			{title}
		</h3>
		{children || link ? (
			<div className="flex flex-shrink-0 items-center gap-2">
				{children}
				{link ? <CardLinkIcon {...link} /> : null}
			</div>
		) : null}
	</div>
);

export default CardLinkIcon;
