import { Ban, Info, PlayCircle, RefreshCw, ShieldCheck } from "lucide-react";
import { approvalBlockReason, approvalReview } from "../../utils/runOutcome";

const ApprovalReviewCard = ({
	run,
	viewer,
	canManage,
	approving,
	onApprove,
	onDecline,
	approveLabel = "Approve and patch",
}) => {
	const lines = approvalReview(run, viewer);
	const blocked = canManage
		? approvalBlockReason(run.approval)
		: approvalBlockReason({ can_approve: false, reason: "no_permission" });
	return (
		<section
			aria-labelledby="approval-review-title"
			className="rounded-lg bg-warning-50 dark:bg-warning-900/30 border border-warning-200 dark:border-warning-600 p-4"
		>
			<div className="flex items-start gap-3">
				<ShieldCheck
					aria-hidden="true"
					className="h-5 w-5 text-warning-600 dark:text-warning-400 mt-0.5 flex-shrink-0"
				/>
				<div className="min-w-0 flex-1">
					<h3
						id="approval-review-title"
						className="text-sm font-semibold text-warning-900 dark:text-warning-100"
					>
						Review before approving
					</h3>
					<ul className="mt-2 space-y-1 text-sm text-warning-900 dark:text-warning-100">
						{lines.map((line) => (
							<li key={line}>{line}</li>
						))}
					</ul>
					{blocked ? (
						<p
							data-testid="approval-blocked-reason"
							className="mt-3 flex items-start gap-2 text-sm text-secondary-700 dark:text-secondary-200"
						>
							<Info className="h-4 w-4 mt-0.5 flex-shrink-0" />
							<span>{blocked}</span>
						</p>
					) : null}
					{canManage && (
						<div className="mt-3 flex flex-col gap-2 sm:flex-row">
							{!blocked && (
								<button
									type="button"
									onClick={onApprove}
									disabled={approving}
									className="btn-primary inline-flex items-center justify-center gap-1.5 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									{approving ? (
										<RefreshCw className="h-4 w-4 animate-spin" />
									) : (
										<PlayCircle className="h-4 w-4" />
									)}
									{approving ? "Approving…" : approveLabel}
								</button>
							)}
							<button
								type="button"
								onClick={onDecline}
								disabled={approving}
								className="btn-outline inline-flex items-center justify-center gap-1.5 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
							>
								<Ban className="h-4 w-4" />
								Decline
							</button>
						</div>
					)}
				</div>
			</div>
		</section>
	);
};

export default ApprovalReviewCard;
