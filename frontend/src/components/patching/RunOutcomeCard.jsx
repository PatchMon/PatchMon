import {
	AlertTriangle,
	Ban,
	CheckCircle2,
	Clipboard,
	Clock,
	Info,
	RefreshCw,
	RotateCcw,
	Server,
	XCircle,
} from "lucide-react";
import { Link } from "react-router-dom";
import { runQuietness } from "../../utils/runOutcome";
import { ResponsiveRunPhaseList, useRunPhases } from "./RunPhaseList";

const TONE = {
	success: {
		icon: CheckCircle2,
		className: "text-success-600 dark:text-success-400",
	},
	warning: {
		icon: AlertTriangle,
		className: "text-warning-600 dark:text-warning-400",
	},
	danger: { icon: XCircle, className: "text-danger-600 dark:text-danger-400" },
	info: { icon: Info, className: "text-primary-600 dark:text-primary-400" },
	neutral: {
		icon: Ban,
		className: "text-secondary-500 dark:text-secondary-300",
	},
};

export const QuietNotice = ({ quiet }) => {
	if (!quiet) return null;
	const warn = quiet.tone === "warning";
	return (
		<p
			role="status"
			data-tone={quiet.tone}
			className={`flex items-start gap-2 text-sm ${
				warn
					? "text-warning-800 dark:text-warning-200"
					: "text-secondary-600 dark:text-secondary-300"
			}`}
		>
			{warn ? (
				<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0 text-warning-600 dark:text-warning-400" />
			) : (
				<Clock className="h-4 w-4 mt-0.5 flex-shrink-0" />
			)}
			<span>{quiet.text}</span>
		</p>
	);
};

const RunOutcomeCard = ({
	run,
	viewer,
	reboot,
	outcome,
	lastOutputAt,
	canRetry,
	retrying,
	onRetry,
	onCopySummary,
}) => {
	const { phases, now } = useRunPhases(run, viewer, reboot);
	const quiet = runQuietness(run, { lastOutputAt, now: Date.now() });
	const tone = TONE[outcome?.tone] || TONE.info;
	const Icon = run.status === "running" ? RefreshCw : tone.icon;
	return (
		<section aria-labelledby="run-outcome-headline" className="card p-4 sm:p-6">
			<div className="flex flex-col gap-4 lg:flex-row lg:items-start lg:justify-between">
				<div className="flex items-start gap-3 min-w-0">
					<Icon
						aria-hidden="true"
						className={`h-6 w-6 mt-0.5 flex-shrink-0 ${tone.className} ${
							run.status === "running" ? "animate-spin" : ""
						}`}
					/>
					<div className="min-w-0">
						<h2
							id="run-outcome-headline"
							className="text-lg font-semibold text-secondary-900 dark:text-white break-words"
						>
							{outcome?.headline}
						</h2>
						{outcome?.detail && (
							<p className="mt-1 text-sm text-secondary-600 dark:text-secondary-300 break-words">
								{outcome.detail}
							</p>
						)}
						{quiet && (
							<div className="mt-2">
								<QuietNotice quiet={quiet} />
							</div>
						)}
					</div>
				</div>
				<div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap lg:flex-nowrap lg:flex-shrink-0">
					{canRetry && (
						<button
							type="button"
							onClick={onRetry}
							disabled={retrying}
							className="btn-primary inline-flex items-center justify-center gap-1.5 min-h-[44px] md:min-h-0 whitespace-nowrap disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{retrying ? (
								<RefreshCw className="h-4 w-4 animate-spin" />
							) : (
								<RotateCcw className="h-4 w-4" />
							)}
							{retrying ? "Retrying…" : "Retry"}
						</button>
					)}
					{run.retried_as_run_id && (
						<Link
							to={`/patching/runs/${run.retried_as_run_id}`}
							className="btn-primary inline-flex items-center justify-center gap-1.5 min-h-[44px] md:min-h-0 whitespace-nowrap"
						>
							<RotateCcw className="h-4 w-4" />
							View retry
						</Link>
					)}
					{run.host_id && (
						<Link
							to={`/hosts/${run.host_id}`}
							className="btn-outline inline-flex items-center justify-center gap-1.5 min-h-[44px] md:min-h-0 whitespace-nowrap"
						>
							<Server className="h-4 w-4" />
							View host
						</Link>
					)}
					<button
						type="button"
						onClick={onCopySummary}
						className="btn-outline inline-flex items-center justify-center gap-1.5 min-h-[44px] md:min-h-0 whitespace-nowrap"
					>
						<Clipboard className="h-4 w-4" />
						Copy summary
					</button>
				</div>
			</div>
			{phases.length > 0 && (
				<div className="mt-5 border-t border-secondary-200 dark:border-secondary-600 pt-4 md:pt-5">
					<h3 className="sr-only">Progress</h3>
					<ResponsiveRunPhaseList
						phases={phases}
						now={now}
						label="Run progress"
					/>
				</div>
			)}
		</section>
	);
};

export default RunOutcomeCard;
