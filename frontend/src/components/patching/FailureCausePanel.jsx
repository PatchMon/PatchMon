import { AlertTriangle } from "lucide-react";
import { failureExplanation } from "../../utils/runOutcome";

const FailureCausePanel = ({ run }) => {
	const failure = failureExplanation(run);
	if (!failure) return null;
	const message = run.error_message ? String(run.error_message).trim() : "";
	const showMessage = message && message !== failure.evidence;
	return (
		<section
			aria-labelledby="run-failure-title"
			className="bg-danger-50 border border-danger-200 rounded-md p-4 dark:bg-danger-900/30 dark:border-danger-700"
		>
			<div className="flex gap-3">
				<AlertTriangle
					aria-hidden="true"
					className="h-5 w-5 text-danger-500 dark:text-danger-400 flex-shrink-0"
				/>
				<div className="min-w-0 flex-1 space-y-2">
					<div>
						<p className="text-xs font-medium text-danger-700 dark:text-danger-300">
							{failure.cause === "unknown" ? "What happened" : "Likely cause"}
						</p>
						<h3
							id="run-failure-title"
							className="text-sm font-semibold text-danger-800 dark:text-danger-100"
						>
							{failure.title}
						</h3>
					</div>
					<p className="text-sm text-danger-800 dark:text-danger-200">
						<span className="font-medium">Next step: </span>
						{failure.nextStep}
					</p>
					{failure.evidence && (
						<div>
							<p className="text-xs text-danger-700 dark:text-danger-300">
								From the log
							</p>
							<pre className="mt-1 text-xs font-mono whitespace-pre-wrap break-words rounded bg-white/70 dark:bg-black/30 px-2 py-1.5 text-danger-900 dark:text-danger-100">
								{failure.evidence}
							</pre>
						</div>
					)}
					{showMessage && (
						<p className="text-xs text-danger-700 dark:text-danger-300 break-words">
							<span className="font-medium">The host reported: </span>
							{message}
						</p>
					)}
				</div>
			</div>
		</section>
	);
};

export default FailureCausePanel;
