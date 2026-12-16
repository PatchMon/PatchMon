import { useQuery } from "@tanstack/react-query";
import {
	AlertOctagon,
	AlertTriangle,
	CheckCircle2,
	ChevronRight,
	Power,
	RefreshCw,
	ShieldAlert,
	UserCheck,
	WifiOff,
	XOctagon,
} from "lucide-react";
import { Link } from "react-router-dom";
import { dashboardAttentionQuery } from "../../queries/pageQueries";
import {
	attentionSentence,
	attentionTone,
	itemActionLabel,
	itemDetail,
} from "../../utils/attention";

const SEVERITY_BADGE = {
	critical:
		"bg-danger-100 text-danger-700 dark:bg-danger-900/30 dark:text-danger-400",
	error:
		"bg-orange-100 text-orange-700 dark:bg-orange-900/30 dark:text-orange-400",
	warning:
		"bg-warning-100 text-warning-700 dark:bg-warning-900/30 dark:text-warning-400",
	info: "bg-primary-100 text-primary-700 dark:bg-primary-900/30 dark:text-primary-400",
};

const REASON_LOOK = {
	offline: { icon: WifiOff, tag: "Offline" },
	failed_run: { icon: XOctagon, tag: "Failed run" },
	approval_yours: { icon: UserCheck, tag: "Approval" },
	approval_waiting: { icon: UserCheck, tag: "Approval" },
	security_updates: { icon: ShieldAlert, tag: "Security" },
	reboot_needed: { icon: Power, tag: "Reboot" },
	critical_alert: { icon: AlertOctagon, tag: "Alert" },
	error_alert: { icon: AlertTriangle, tag: "Alert" },
};

const TONE = {
	ok: {
		icon: CheckCircle2,
		className: "text-success-600 dark:text-success-400",
	},
	warning: {
		icon: AlertTriangle,
		className: "text-warning-600 dark:text-warning-400",
	},
	danger: {
		icon: AlertTriangle,
		className: "text-danger-600 dark:text-danger-400",
	},
};

const AttentionRow = ({ item }) => {
	const look = REASON_LOOK[item.reasons?.[0]?.code] || {
		icon: AlertTriangle,
		tag: "Attention",
	};
	const Icon = look.icon;
	const badge = SEVERITY_BADGE[item.severity] || SEVERITY_BADGE.info;
	return (
		<li>
			<Link
				to={item.link}
				className="flex items-start gap-3 px-2 -mx-2 py-3 min-h-[44px] rounded-lg hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
			>
				<span
					className={`mt-0.5 inline-flex h-7 w-7 flex-shrink-0 items-center justify-center rounded-md ${badge}`}
					aria-hidden="true"
				>
					<Icon className="h-4 w-4" />
				</span>
				<span className="flex-1 min-w-0">
					<span className="flex flex-wrap items-center gap-x-2 gap-y-1">
						<span className="text-sm font-medium text-secondary-900 dark:text-white break-words">
							{item.title}
						</span>
						<span
							className={`inline-flex items-center px-2 py-0.5 rounded text-xs font-medium ${badge}`}
						>
							{look.tag}
						</span>
					</span>
					<span className="block text-sm text-secondary-600 dark:text-secondary-300 mt-0.5 break-words">
						{itemDetail(item)}
					</span>
				</span>
				<span className="flex flex-shrink-0 items-center gap-1 self-center text-sm font-medium text-primary-600 dark:text-primary-400">
					<span className="hidden sm:inline">{itemActionLabel(item)}</span>
					<ChevronRight className="h-4 w-4" aria-hidden="true" />
				</span>
			</Link>
		</li>
	);
};

const NeedsAttention = () => {
	const { data, isLoading, isError, refetch, isFetching } = useQuery({
		...dashboardAttentionQuery,
		refetchInterval: 60 * 1000,
	});

	if (isLoading) {
		return (
			<section
				className="card p-4 sm:p-6 page-fallback-delayed"
				aria-busy="true"
				aria-label="Needs attention"
			>
				<div className="flex items-center gap-3 text-sm text-secondary-600 dark:text-secondary-300">
					<RefreshCw className="h-4 w-4 animate-spin text-primary-600" />
					Checking what needs attention
				</div>
			</section>
		);
	}

	if (!data) {
		if (!isError) return null;
		return (
			<section
				className="card p-4 sm:p-6"
				aria-label="Needs attention"
				role="alert"
			>
				<div className="flex flex-wrap items-center gap-3">
					<AlertTriangle className="h-5 w-5 text-danger-600 dark:text-danger-400" />
					<p className="text-sm text-secondary-900 dark:text-white flex-1 min-w-0">
						Could not load what needs attention.
					</p>
					<button
						type="button"
						onClick={() => refetch()}
						disabled={isFetching}
						className="btn-outline text-sm min-h-[44px] md:min-h-0"
					>
						Try again
					</button>
				</div>
			</section>
		);
	}

	const tone = TONE[attentionTone(data)];
	const ToneIcon = tone.icon;
	const items = data.items || [];
	const total = data.total ?? items.length;

	return (
		<section
			className="card p-4 sm:p-6"
			aria-labelledby="needs-attention-sentence"
		>
			<div className="flex items-start gap-3">
				<ToneIcon
					className={`h-6 w-6 flex-shrink-0 mt-0.5 ${tone.className}`}
					aria-hidden="true"
				/>
				<div className="flex-1 min-w-0">
					<p className="text-xs font-medium text-secondary-500 dark:text-secondary-400">
						{items.length > 0
							? "Needs attention"
							: data.summary?.total_hosts === 0
								? "Getting started"
								: "All clear"}
					</p>
					<h2
						id="needs-attention-sentence"
						className="text-lg font-medium text-secondary-900 dark:text-white break-words"
					>
						{attentionSentence(data)}
					</h2>
				</div>
			</div>
			{isError && (
				<p className="mt-3 text-xs text-secondary-500 dark:text-secondary-400">
					Could not refresh. Showing what was loaded before.
				</p>
			)}
			{items.length > 0 && (
				<ul className="mt-3 sm:ml-9 divide-y divide-secondary-200 dark:divide-secondary-600">
					{items.map((item) => (
						<AttentionRow key={item.id} item={item} />
					))}
				</ul>
			)}
			{total > items.length && (
				<p className="mt-2 sm:ml-9 text-xs text-secondary-500 dark:text-secondary-400">
					Showing the {items.length} most urgent.
				</p>
			)}
		</section>
	);
};

export default NeedsAttention;
