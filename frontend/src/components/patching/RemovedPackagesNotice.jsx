import { AlertTriangle } from "lucide-react";
import { removedPackagesTitle } from "../../utils/patchRun";
import { PackageNameList } from "../PackageListDisplay";

const RemovedPackagesNotice = ({
	run,
	compact = false,
	truncatedText = "See the shell output for the full list.",
}) => {
	const removed = run?.packages_removed || [];
	if (removed.length === 0 && !run?.packages_removed_truncated) return null;
	return (
		<div
			role="status"
			data-testid="removed-packages"
			className={`rounded-lg bg-warning-50 dark:bg-warning-900/30 border border-warning-200 dark:border-warning-600 flex items-start gap-2 ${compact ? "p-2 mb-2" : "p-4"}`}
		>
			<AlertTriangle
				aria-hidden="true"
				className="h-4 w-4 text-warning-600 dark:text-warning-400 mt-0.5 flex-shrink-0"
			/>
			<div className="min-w-0 text-warning-800 dark:text-warning-200">
				<p className={`font-medium ${compact ? "text-xs" : "text-sm"}`}>
					{removedPackagesTitle(run)}
				</p>
				<div className={`mt-0.5 ${compact ? "text-xs" : "text-sm"}`}>
					<PackageNameList
						packages={removed}
						packageIds={run.package_ids || {}}
						showIcon={false}
					/>
					{run.packages_removed_truncated && <p>{truncatedText}</p>}
				</div>
			</div>
		</div>
	);
};

export default RemovedPackagesNotice;
