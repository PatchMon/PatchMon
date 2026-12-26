import { editionText } from "../../utils/edition";

const PlanPageTitle = ({ title, account, children }) => {
	const { entitlements, inactive, refused } = account;
	const plan =
		refused?.label ??
		(inactive ? "Licence not active" : editionText(entitlements));
	return (
		<div className="flex flex-wrap items-center justify-between gap-3">
			<div className="flex flex-wrap items-center gap-2">
				<h1 className="sr-only text-2xl font-semibold text-secondary-900 lg:not-sr-only dark:text-white">
					{title}
				</h1>
				{plan && (
					<span
						className={refused || inactive ? "badge-danger" : "badge-primary"}
					>
						{plan}
					</span>
				)}
			</div>
			{children}
		</div>
	);
};

export default PlanPageTitle;
