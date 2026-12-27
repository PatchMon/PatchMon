import LoadError from "./LoadError";

const FailedCard = ({ title, query, what = "these figures" }) => (
	<div className="card p-4 sm:p-6 w-full h-full flex flex-col gap-4">
		<h3 className="text-lg font-medium text-secondary-900 dark:text-white">
			{title}
		</h3>
		<LoadError query={query} what={what} compact />
	</div>
);

export default FailedCard;
