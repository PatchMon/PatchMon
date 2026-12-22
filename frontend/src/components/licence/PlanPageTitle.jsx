import { editionText } from "../../utils/edition";

const PlanPageTitle = ({ title, account }) => {
	const { entitlements, inactive } = account;
	const plan = inactive ? "Licence not active" : editionText(entitlements);
	return (
		<div className="flex flex-wrap items-center gap-2">
			<h1 className="sr-only text-2xl font-semibold text-secondary-900 lg:not-sr-only dark:text-white">
				{title}
			</h1>
			{plan && (
				<span className={inactive ? "badge-danger" : "badge-primary"}>
					{plan}
				</span>
			)}
		</div>
	);
};

export default PlanPageTitle;
