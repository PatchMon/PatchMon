import { CheckCircle, Clock, RefreshCw } from "lucide-react";

const CONTENT = {
	waiting: {
		title: "Waiting for confirmation",
		text: "Finish in the portal tab. This page updates when your plan changes.",
	},
	stopped: {
		title: "No change yet",
		text: "PatchMon has stopped checking.",
	},
	changed: {
		title: "Your plan has been updated",
		text: "This page shows the new details.",
	},
};

const STOPPED_ADVICE = {
	refresh:
		"If you have finished in the portal, use Refresh licence now on the Licence page.",
	ask: "If you have finished in the portal, your admin can refresh the licence on the Licence page.",
	check: "If you have finished in the portal, check again.",
};

const PurchaseWait = ({ wait }) => {
	const content = CONTENT[wait.phase];
	const Icon = wait.phase === "changed" ? CheckCircle : Clock;

	return (
		<div role="status" className={content ? undefined : "sr-only"}>
			{content && (
				<div className="flex flex-col gap-3 rounded-md border border-primary-200 bg-primary-50 p-3 text-sm text-primary-900 sm:flex-row sm:items-center dark:border-primary-700 dark:bg-primary-900/30 dark:text-primary-100">
					<Icon className="hidden h-5 w-5 flex-shrink-0 sm:block" />
					<div className="min-w-0 flex-1">
						<p className="font-medium">{content.title}</p>
						<p>
							{content.text}
							{wait.phase === "stopped" && ` ${STOPPED_ADVICE[wait.advice]}`}
						</p>
						{wait.problem && <p className="mt-1">{wait.problem}</p>}
					</div>
					<div className="flex flex-wrap gap-2">
						{wait.phase !== "changed" && (
							<button
								type="button"
								onClick={wait.checkNow}
								disabled={wait.checking}
								className="btn-outline inline-flex min-h-[44px] items-center gap-2 disabled:cursor-not-allowed disabled:opacity-50"
							>
								<RefreshCw
									className={`h-4 w-4 ${wait.checking ? "animate-spin" : ""}`}
								/>
								Check now
							</button>
						)}
						<button
							type="button"
							onClick={wait.dismiss}
							className="btn-outline min-h-[44px]"
						>
							Dismiss
						</button>
					</div>
				</div>
			)}
		</div>
	);
};

export default PurchaseWait;
