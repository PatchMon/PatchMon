import {
	AppWindow,
	ChevronDown,
	FileSearch,
	FileWarning,
	Network,
	Package,
	RefreshCw,
	RotateCcw,
	Shield,
	ShieldAlert,
	UserX,
	Wrench,
} from "lucide-react";
import { useId, useState } from "react";
import { Link } from "react-router-dom";
import {
	ACTION_KIND_LABELS,
	actionHosts,
	actionPackageNames,
	canPatchAction,
	FIXING_KINDS,
	priorityMeta,
} from "./vulnUtils";

export const ACTION_ICONS = {
	upgrade_package: Package,
	update_application: AppWindow,
	reboot: RotateCcw,
	update_agent: RefreshCw,
	mitigate_not_offered: ShieldAlert,
	mitigate_no_fix: ShieldAlert,
	close_port: Network,
	enable_firewall: Shield,
	lock_user: UserX,
	renew_cert: FileWarning,
	investigate_unmanaged: FileSearch,
};

const ICON_TONE = {
	1: "bg-danger-100 text-danger-700 dark:bg-danger-900/40 dark:text-danger-300",
	2: "bg-orange-100 text-orange-700 dark:bg-orange-900/40 dark:text-orange-300",
	3: "bg-primary-100 text-primary-700 dark:bg-primary-900/40 dark:text-primary-300",
	4: "bg-secondary-100 text-secondary-600 dark:bg-secondary-700 dark:text-secondary-200",
};

const Impact = ({ value, label, tone = "" }) =>
	value > 0 ? (
		<span className="inline-flex items-baseline gap-1 text-xs text-secondary-600 dark:text-white/80">
			<span className={`text-sm font-semibold tabular-nums ${tone}`}>
				{value.toLocaleString("en-GB")}
			</span>
			{label}
		</span>
	) : null;

const MAX_LIST = 12;

const ListBlock = ({ title, items, render }) =>
	items.length > 0 ? (
		<div>
			<p className="text-xs font-medium text-secondary-500 dark:text-white/70 mb-1.5">
				{title} ({items.length})
			</p>
			<div className="flex flex-wrap gap-1.5">
				{items.slice(0, MAX_LIST).map(render)}
				{items.length > MAX_LIST && (
					<span className="text-xs text-secondary-500 dark:text-white/70 self-center">
						and {items.length - MAX_LIST} more
					</span>
				)}
			</div>
		</div>
	) : null;

const ActionCard = ({
	action,
	rank,
	canManage,
	onPatch,
	onViewCves,
	compact = false,
}) => {
	const [open, setOpen] = useState(false);
	const detailsId = useId();
	const Icon = ACTION_ICONS[action.kind] || Wrench;
	const priority = Number(action.priority) || 4;
	const pri = priorityMeta(priority);
	const hosts = [
		...new Map(actionHosts(action).map((h) => [h.id, h])).values(),
	];
	const packages = actionPackageNames(action);
	const cves = [
		...new Set(
			(action.cves || []).map((c) => (typeof c === "string" ? c : c?.id)),
		),
	];
	const impact = action.impact || {};
	const patchable = canPatchAction(action);

	return (
		<li className="py-4 first:pt-0 last:pb-0">
			<div className="flex gap-3 sm:gap-4">
				<div className="flex flex-col items-center gap-1 flex-shrink-0">
					{rank !== undefined && (
						<span className="text-xs font-semibold text-secondary-400 dark:text-white/50 tabular-nums">
							{rank}
						</span>
					)}
					<span
						className={`flex h-9 w-9 items-center justify-center rounded-lg ${ICON_TONE[priority] || ICON_TONE[4]}`}
					>
						<Icon className="h-5 w-5" aria-hidden="true" />
					</span>
				</div>
				<div className="min-w-0 flex-1">
					<div className="flex flex-wrap items-center gap-2">
						<span className={`${pri.badge} w-fit`}>{pri.label}</span>
						<span className="text-xs text-secondary-500 dark:text-white/70">
							{ACTION_KIND_LABELS[action.kind] || action.kind}
						</span>
					</div>
					<p className="mt-1 text-sm sm:text-base font-medium text-secondary-900 dark:text-white break-words">
						{action.title}
					</p>
					{action.why && !compact && (
						<p className="mt-1 text-sm text-secondary-600 dark:text-white/80 break-words">
							{action.why}
						</p>
					)}
					<div className="mt-2 flex flex-wrap gap-x-4 gap-y-1">
						<Impact
							value={impact.cves || 0}
							label={`${impact.cves === 1 ? "CVE" : "CVEs"}${FIXING_KINDS.has(action.kind) ? " fixed" : ""}`}
						/>
						<Impact
							value={impact.critical || 0}
							label="critical"
							tone="text-danger-600 dark:text-danger-400"
						/>
						<Impact
							value={impact.kev || 0}
							label="known exploited"
							tone="text-danger-700 dark:text-danger-300"
						/>
						<Impact
							value={impact.hosts || hosts.length}
							label={(impact.hosts || hosts.length) === 1 ? "host" : "hosts"}
						/>
					</div>
					{open && (
						<div id={detailsId} className="mt-3 space-y-3">
							<ListBlock
								title="Hosts"
								items={hosts}
								render={(h) => (
									<Link
										key={h.id}
										to={`/hosts/${h.id}?tab=vulnerabilities`}
										className="badge-secondary hover:underline font-mono"
									>
										{h.hostname || h.id}
									</Link>
								)}
							/>
							<ListBlock
								title="Packages"
								items={packages}
								render={(p) => (
									<span key={p} className="badge-primary font-mono">
										{p}
									</span>
								)}
							/>
							<ListBlock
								title="CVEs"
								items={cves.filter(Boolean)}
								render={(c) =>
									onViewCves ? (
										<button
											key={c}
											type="button"
											onClick={() => onViewCves(c)}
											className="badge-secondary font-mono hover:underline"
										>
											{c}
										</button>
									) : (
										<span key={c} className="badge-secondary font-mono">
											{c}
										</span>
									)
								}
							/>
						</div>
					)}
				</div>
				<div className="flex flex-col sm:flex-row items-end sm:items-start gap-2 flex-shrink-0">
					{patchable && canManage && onPatch && (
						<button
							type="button"
							onClick={() => onPatch(action)}
							className="btn-primary flex items-center gap-1.5 px-3 min-h-[44px] sm:min-h-[36px] text-sm whitespace-nowrap"
							aria-label={`Patch ${hosts.length} ${hosts.length === 1 ? "host" : "hosts"}: ${action.title}`}
						>
							<Wrench className="h-4 w-4 flex-shrink-0" />
							<span className="hidden sm:inline">
								Patch {hosts.length} {hosts.length === 1 ? "host" : "hosts"}
							</span>
						</button>
					)}
					{!compact && (
						<button
							type="button"
							onClick={() => setOpen((v) => !v)}
							aria-expanded={open}
							aria-controls={detailsId}
							aria-label={`${open ? "Hide" : "Show"} details: ${action.title}`}
							className="btn-outline px-2 min-h-[44px] sm:min-h-[36px]"
						>
							<ChevronDown
								className={`h-4 w-4 transition-transform duration-200 ${open ? "rotate-180" : ""}`}
							/>
						</button>
					)}
				</div>
			</div>
		</li>
	);
};

export default ActionCard;
