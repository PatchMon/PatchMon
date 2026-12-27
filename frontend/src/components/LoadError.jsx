import { AlertTriangle } from "lucide-react";
import {
	failedToLoad,
	largestEntries,
	loadErrorText,
	loadState,
} from "../utils/loadErrors";
import ErrorPanel from "./ErrorPanel";
import LargestEntries from "./LargestEntries";

const sentence = (text) => (/[.!?]$/.test(text) ? text : `${text}.`);

const LoadError = ({ query, what, note, onDelete, compact = false }) => {
	const failed = [query]
		.flat()
		.filter((q) => q.isError && !(compact && loadState(q) === "forbidden"));
	if (failed.length === 0) return null;
	const { error } = failed.find((q) => failedToLoad(q)) ?? failed[0];
	const again = failed.filter((q) => loadState(q) !== "forbidden");
	const retry =
		again.length > 0 &&
		(() => {
			for (const q of again) q.refetch();
		});
	const nothing = failedToLoad(...failed);
	const largest = largestEntries(error);
	if (nothing && !compact) {
		return (
			<ErrorPanel
				title={`Could not load ${what}`}
				error={error}
				onRetry={retry}
			>
				{onDelete && largest.length > 0 && (
					<LargestEntries entries={largest} onDelete={onDelete} />
				)}
			</ErrorPanel>
		);
	}
	return (
		<div
			role={nothing ? "alert" : "status"}
			className={`flex items-start gap-2 text-sm ${
				nothing
					? "text-danger-700 dark:text-danger-300"
					: "text-warning-700 dark:text-warning-300"
			}`}
		>
			<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0" />
			<p className="min-w-0 [overflow-wrap:anywhere]">
				{nothing
					? `Could not load ${what}. ${sentence(loadErrorText(error))}`
					: `Could not refresh ${what}. You see what was loaded before.`}
				{note && ` ${note}`}{" "}
				{retry && (
					<button
						type="button"
						onClick={retry}
						className="block md:inline min-h-[44px] md:min-h-0 font-medium underline"
					>
						Try again
					</button>
				)}
			</p>
		</div>
	);
};

export default LoadError;
