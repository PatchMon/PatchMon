import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	ArrowUpRight,
	Server,
	UserCheck,
	X,
} from "lucide-react";
import { useRef } from "react";
import { Link } from "react-router-dom";
import { alertDetailKey } from "../../hooks/useAlertMutations";
import {
	alertAge,
	historyNote,
	historySentence,
	isSystemEntry,
	metadataRows,
	userLabel,
} from "../../utils/alertHandling";
import { ASSIGNMENT_ACTIONS, alertGuide } from "../../utils/alertLabels";
import {
	alertsAPI,
	dashboardAPI,
	formatDate,
	formatRelativeTime,
	settingsAPI,
} from "../../utils/api";
import { failedUnknown } from "../../utils/loadErrors";
import HostStatusPills from "../HostStatusPills";
import LoadError from "../LoadError";
import GuideLink from "../ui/GuideLink";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";
import { SeverityBadge, StatusBadge, TypeBadge } from "./alertBadges";

const SECTION_TITLE =
	"text-sm font-medium text-secondary-900 dark:text-white mb-2";

const positiveInt = (raw, fallback) => {
	const n = Number.parseInt(raw, 10);
	return Number.isFinite(n) && n > 0 ? n : fallback;
};

const cachedListAlert = (queryClient, id) => {
	for (const [, page] of queryClient.getQueriesData({
		queryKey: ["alerts", "page"],
	})) {
		const hit = page?.data?.find?.((a) => a.id === id);
		if (hit) return hit;
	}
	return undefined;
};

const AlertHostCard = ({ hostId }) => {
	const host = useQuery({
		queryKey: ["alert-host", hostId],
		queryFn: () =>
			dashboardAPI.getHostDetail(hostId, { limit: 1 }).then((r) => r.data),
		refetchInterval: 30000,
		retry: false,
	});
	const apiId = host.data?.api_id;
	const ws = useQuery({
		queryKey: ["alert-host-ws", apiId],
		queryFn: () =>
			dashboardAPI.getWsStatusByApiId(apiId).then((r) => r.data?.data ?? null),
		enabled: Boolean(apiId),
		refetchInterval: 15000,
		retry: false,
	});
	const { data: settings } = useQuery({
		queryKey: ["settings", "public"],
		queryFn: () => settingsAPI.getPublic().then((res) => res.data),
		staleTime: 5 * 60 * 1000,
	});
	const { data: hostDownConfig } = useQuery({
		queryKey: ["alert-config", "host_down"],
		queryFn: () =>
			alertsAPI.getAlertConfigByType("host_down").then((res) => res.data.data),
		staleTime: 5 * 60 * 1000,
		retry: false,
	});

	const status = host.error?.response?.status;
	let body;
	if (host.isLoading) {
		body = (
			<p className="text-sm text-secondary-500 dark:text-secondary-300">
				Loading host...
			</p>
		);
	} else if (status === 403) {
		body = (
			<p className="text-sm text-secondary-500 dark:text-secondary-300">
				Your role cannot view hosts, so the host's current status is not shown.
			</p>
		);
	} else if (host.error && (status === 404 || !host.data)) {
		body = (
			<p className="text-sm text-secondary-500 dark:text-secondary-300">
				{status === 404
					? "This host no longer exists."
					: "The host's current status could not be loaded."}
			</p>
		);
	} else {
		const h = host.data;
		const pillsHost = {
			...h,
			updatesCount: h.stats?.outdated_packages || 0,
			securityUpdatesCount: h.stats?.security_updates || 0,
			totalPackagesCount: h.stats?.total_packages,
		};
		const connected = ws.data ? Boolean(ws.data.connected) : null;
		const sentence = [
			connected === null
				? null
				: connected
					? "The agent is connected now."
					: "The agent is not connected now.",
			h.last_update
				? `Last report ${formatRelativeTime(h.last_update)}.`
				: "The agent has not reported yet.",
		]
			.filter(Boolean)
			.join(" ");
		body = (
			<>
				<div className="flex items-center justify-between gap-3">
					<span className="font-medium text-secondary-900 dark:text-white break-all">
						{h.friendly_name || h.hostname}
					</span>
					<Link
						to={`/hosts/${hostId}`}
						className="inline-flex items-center gap-1 text-sm text-primary-600 dark:text-primary-400 hover:underline min-h-[44px] md:min-h-0 flex-shrink-0"
					>
						View host
						<ArrowUpRight className="h-4 w-4" />
					</Link>
				</div>
				<div className="mt-2 flex flex-wrap gap-1.5">
					<HostStatusPills
						host={pillsHost}
						wsStatus={ws.data ?? undefined}
						hostDownThresholdSeconds={positiveInt(
							hostDownConfig?.metadata?.threshold,
							30,
						)}
						updateIntervalMinutes={positiveInt(settings?.update_interval, 60)}
					/>
				</div>
				<p className="mt-2 text-sm text-secondary-600 dark:text-secondary-300">
					{sentence}
				</p>
			</>
		);
	}

	return (
		<section aria-labelledby="alert-host-title">
			<h3 id="alert-host-title" className={SECTION_TITLE}>
				<Server className="inline h-4 w-4 mr-1.5 -mt-0.5 text-secondary-400" />
				Affected host
			</h3>
			<div className="rounded-lg border border-secondary-200 dark:border-secondary-600 p-3">
				{body}
			</div>
		</section>
	);
};

const AlertDrawer = ({
	alertId,
	onClose,
	me,
	canListUsers,
	users = [],
	workflowActions = [],
	resolutionActions = [],
	mutations,
}) => {
	const panelRef = useRef(null);
	const closeRef = useRef(null);
	const queryClient = useQueryClient();
	useDialogFocus(panelRef, {
		isOpen: Boolean(alertId),
		onClose,
		initialFocusRef: closeRef,
	});

	const detail = useQuery({
		queryKey: alertDetailKey(alertId),
		queryFn: () => alertsAPI.getAlert(alertId).then((r) => r.data.data),
		enabled: Boolean(alertId),
		placeholderData: () => cachedListAlert(queryClient, alertId),
		retry: false,
	});
	const history = useQuery({
		queryKey: ["alert-history", alertId],
		queryFn: () =>
			alertsAPI.getAlertHistory(alertId).then((r) => ({
				entries: r.data.data || [],
				total: r.data.total ?? 0,
			})),
		enabled: Boolean(alertId),
	});

	if (!alertId) return null;

	const stepActions = workflowActions.filter(
		(a) => !ASSIGNMENT_ACTIONS.has(a.name),
	);

	const alert = detail.data;
	const entries = history.data?.entries || [];
	const people = {};
	for (const u of users) people[u.id] = userLabel(u);
	if (alert?.users_assigned?.id)
		people[alert.users_assigned.id] = userLabel(alert.users_assigned);
	for (const e of entries) {
		if (e.user?.id) people[e.user.id] = userLabel(e.user);
	}
	const ctx = {
		meId: me?.id,
		people,
		actions: [...workflowActions, ...resolutionActions],
	};

	const assignedId = alert?.assigned_to_user_id || "";
	const assignedToMe = Boolean(me?.id) && assignedId === me.id;
	const assigneeSentence = !assignedId
		? "Nobody is assigned."
		: assignedToMe
			? "Assigned to you."
			: `Assigned to ${userLabel(alert.users_assigned) || people[assignedId] || "another user"}.`;
	const unacknowledged =
		alert?.handling_state === "urgent" ||
		alert?.handling_state === "unacknowledged";
	const stateSentence = unacknowledged
		? "Nobody has acknowledged it yet."
		: alert?.current_state?.action
			? `${historySentence(
					{
						action: alert.current_state.action,
						user: alert.current_state.user,
						user_id: alert.current_state.user?.id || null,
					},
					ctx,
				)}.`
			: null;
	const hostId =
		typeof alert?.metadata?.host_id === "string" ? alert.metadata.host_id : "";
	const rows = metadataRows(alert?.metadata);
	const guide = alertGuide(alert?.type);
	const busy = mutations.performAction.isPending || mutations.assign.isPending;
	const assignTo = (user) =>
		mutations.assign.mutate({ alertId, user: user || null });

	let content;
	if (detail.isLoading && !alert) {
		content = (
			<p className="text-sm text-secondary-500 dark:text-secondary-300">
				Loading alert...
			</p>
		);
	} else if (!alert) {
		content = (
			<div className="flex items-start gap-3 rounded-lg bg-danger-50 dark:bg-danger-900/30 p-4">
				<AlertTriangle className="h-5 w-5 text-danger-500 flex-shrink-0" />
				<p className="text-sm text-danger-800 dark:text-danger-200">
					{detail.error?.response?.status === 404
						? "This alert no longer exists. It may have been deleted or cleaned up."
						: "The alert could not be loaded."}
				</p>
			</div>
		);
	} else {
		content = (
			<>
				<ul className="space-y-1 text-sm text-secondary-700 dark:text-secondary-200">
					<li>
						Raised{" "}
						<time
							dateTime={alert.created_at}
							title={formatDate(alert.created_at)}
						>
							{formatRelativeTime(alert.created_at)}
						</time>
						.
					</li>
					<li>{alertAge(alert)}.</li>
					{stateSentence && <li>{stateSentence}</li>}
					<li>{assigneeSentence}</li>
				</ul>

				{alert.message && (
					<p className="text-sm text-secondary-900 dark:text-white whitespace-pre-wrap break-words">
						{alert.message}
					</p>
				)}
				{guide && <GuideLink href={guide.href}>{guide.label}</GuideLink>}

				{hostId && <AlertHostCard hostId={hostId} />}

				<section aria-labelledby="alert-assign-title">
					<h3 id="alert-assign-title" className={SECTION_TITLE}>
						Assignment
					</h3>
					<div className="flex flex-col sm:flex-row sm:items-center gap-2">
						{canListUsers && (
							<select
								value={assignedId}
								onChange={(e) =>
									assignTo(users.find((u) => u.id === e.target.value))
								}
								aria-label="Assign to"
								disabled={busy}
								className="flex-1 min-h-[44px] md:min-h-0 px-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm"
							>
								<option value="">Unassigned</option>
								{users.map((u) => (
									<option key={u.id} value={u.id}>
										{userLabel(u)}
									</option>
								))}
							</select>
						)}
						{!assignedToMe && (
							<button
								type="button"
								onClick={() => assignTo(me)}
								disabled={busy || !me?.id}
								className="btn-outline gap-2 min-h-[44px] md:min-h-0"
							>
								<UserCheck className="h-4 w-4" />
								Assign to me
							</button>
						)}
						{!canListUsers && assignedToMe && (
							<button
								type="button"
								onClick={() => assignTo(null)}
								disabled={busy}
								className="btn-outline min-h-[44px] md:min-h-0"
							>
								Unassign
							</button>
						)}
					</div>
					{!canListUsers && (
						<p className="mt-2 text-xs text-secondary-500 dark:text-secondary-300">
							Your role cannot list other users, so you can assign alerts only
							to yourself.
						</p>
					)}
				</section>

				{(stepActions.length > 0 || resolutionActions.length > 0) && (
					<section aria-labelledby="alert-actions-title">
						<h3 id="alert-actions-title" className={SECTION_TITLE}>
							Actions
						</h3>
						<div className="flex flex-wrap gap-2">
							{stepActions.map((action) => (
								<button
									key={action.name}
									type="button"
									onClick={() =>
										mutations.performAction.mutate({
											alertId,
											action: action.name,
										})
									}
									disabled={busy}
									aria-pressed={
										alert.current_state?.action?.toLowerCase() === action.name
									}
									className="btn-outline min-h-[44px] md:min-h-0"
								>
									{action.display_name}
								</button>
							))}
							{resolutionActions.map((action) => (
								<button
									key={action.name}
									type="button"
									onClick={() =>
										mutations.performAction.mutate({
											alertId,
											action: action.name,
										})
									}
									disabled={busy}
									className="btn-success min-h-[44px] md:min-h-0"
								>
									{action.display_name}
								</button>
							))}
						</div>
					</section>
				)}

				{rows.length > 0 && (
					<section aria-labelledby="alert-details-title-rows">
						<h3 id="alert-details-title-rows" className={SECTION_TITLE}>
							Details
						</h3>
						<dl className="divide-y divide-secondary-200 dark:divide-secondary-600 rounded-lg border border-secondary-200 dark:border-secondary-600">
							{rows.map((row) => (
								<div
									key={row.key}
									className="grid grid-cols-3 gap-3 px-3 py-2 text-sm"
								>
									<dt className="text-secondary-500 dark:text-secondary-300">
										{row.label}
									</dt>
									<dd
										className={`col-span-2 text-secondary-900 dark:text-white break-all ${row.machine ? "font-mono text-xs leading-5" : ""}`}
									>
										{row.value}
									</dd>
								</div>
							))}
						</dl>
					</section>
				)}

				<section aria-labelledby="alert-history-title">
					<h3 id="alert-history-title" className={SECTION_TITLE}>
						History
					</h3>
					{history.isLoading ? (
						<p className="text-sm text-secondary-500 dark:text-secondary-300">
							Loading history...
						</p>
					) : failedUnknown(history) ? (
						<LoadError query={history} what="the history" compact />
					) : entries.length === 0 ? (
						<p className="text-sm text-secondary-500 dark:text-secondary-300">
							No history recorded.
						</p>
					) : (
						<ol className="space-y-2">
							{entries.map((entry) => {
								const note = historyNote(entry);
								return (
									<li
										key={entry.id}
										className="rounded-md bg-secondary-50 dark:bg-white/5 px-3 py-2"
									>
										<p className="text-sm text-secondary-900 dark:text-white">
											{historySentence(entry, ctx)}
											{isSystemEntry(entry) && (
												<span className="ml-2 badge-secondary align-middle">
													System
												</span>
											)}
										</p>
										{note && (
											<p className="text-xs text-secondary-600 dark:text-secondary-300">
												{note}
											</p>
										)}
										<p className="text-xs text-secondary-500 dark:text-secondary-400">
											<time
												dateTime={entry.created_at}
												title={formatDate(entry.created_at)}
											>
												{formatRelativeTime(entry.created_at)}
											</time>
											{" · "}
											{formatDate(entry.created_at)}
										</p>
									</li>
								);
							})}
						</ol>
					)}
					{history.data?.total > entries.length && (
						<p className="mt-2 text-xs text-secondary-500 dark:text-secondary-400">
							Showing the newest {entries.length} of {history.data.total}{" "}
							entries.
						</p>
					)}
				</section>
			</>
		);
	}

	return (
		<ModalPortal>
			<div className="fixed inset-0 z-[120] flex justify-end bg-black/50">
				<button
					type="button"
					className="fixed inset-0 cursor-default"
					aria-label="Close alert details"
					tabIndex={-1}
					onClick={onClose}
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby="alert-drawer-title"
					className="relative z-10 h-full w-full sm:max-w-xl bg-white dark:bg-secondary-800 shadow-xl flex flex-col"
				>
					<div className="px-4 sm:px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex items-start justify-between gap-3 flex-shrink-0">
						<div className="min-w-0">
							{alert && (
								<div className="flex flex-wrap items-center gap-1.5 mb-2">
									<SeverityBadge severity={alert.severity} />
									<StatusBadge alert={alert} />
									<TypeBadge type={alert.type} />
								</div>
							)}
							<h2
								id="alert-drawer-title"
								className="text-lg font-medium text-secondary-900 dark:text-white break-words"
							>
								{alert?.title || "Alert"}
							</h2>
						</div>
						<button
							ref={closeRef}
							type="button"
							onClick={onClose}
							aria-label="Close"
							className="p-2 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 min-h-[44px] min-w-[44px] flex items-center justify-center flex-shrink-0"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<div className="flex-1 overflow-y-auto px-4 sm:px-6 py-4 space-y-5">
						{content}
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default AlertDrawer;
