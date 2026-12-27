import { editionText } from "../../utils/edition";

const PlanPageTitle = ({ title, account, children }) => {
	const { entitlements, inactive, refused, manager, provided } = account;
	const problem =
		!manager || provided
			? (refused?.label ?? (inactive ? "Licence not active" : null))
			: null;
	const plan = manager || !problem ? editionText(entitlements) : null;
	return (
		<div className="flex flex-wrap items-center justify-between gap-3">
			<div className="flex flex-wrap items-center gap-2">
				<h1 className="sr-only text-2xl font-semibold text-secondary-900 lg:not-sr-only dark:text-white">
					{title}
				</h1>
				{plan && (
					<span className="badge-primary [overflow-wrap:anywhere]">{plan}</span>
				)}
				{problem && <span className="badge-danger">{problem}</span>}
			</div>
			{children}
		</div>
	);
};

export default PlanPageTitle;
