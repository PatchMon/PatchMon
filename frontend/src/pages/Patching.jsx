import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	CheckCircle,
	CheckSquare,
	ChevronDown,
	ChevronLeft,
	ChevronRight,
	Clock,
	History,
	PlayCircle,
	RefreshCw,
	Search,
	Server,
	Shield,
	Square,
	Trash2,
	User,
	Users,
	X,
} from "lucide-react";
import { Fragment, useEffect, useState } from "react";
import {
	Link,
	useLocation,
	useNavigate,
	useSearchParams,
} from "react-router-dom";
import BulkActionBar from "../components/BulkActionBar";
import { useGlassSegmented } from "../components/glass/useGlassSegmented";
import LoadError from "../components/LoadError";
import PageHeader, { HeaderTabs } from "../components/layout/PageHeader";
import { CompactPackageSummary } from "../components/PackageListDisplay";
import { PatchRunStatusBadge } from "../components/PatchRunStatusBadge";
import PatchWizard from "../components/PatchWizard";
import PatchingStats from "../components/patching/PatchingStats";
import RunApiCredential from "../components/patching/RunApiCredential";
import RunsHostFilter from "../components/patching/RunsHostFilter";
import RunsNeedYou from "../components/patching/RunsNeedYou";
import MobileSelectAll from "../components/ui/MobileSelectAll";
import TableShell from "../components/ui/TableShell";
import { useSettings } from "../contexts/SettingsContext";
import { useClientMode } from "../ee/msp/useClientMode";
import { searchWithoutTab, useTabParam } from "../hooks/useTabParam";
import { patchingDashboardQuery } from "../queries/pageQueries";
import { adminHostsAPI, formatDate, hostGroupsAPI } from "../utils/api";
import { failedToLoad } from "../utils/loadErrors";
import { patchingAPI } from "../utils/patchingApi";
import { hasExtraDependencies } from "../utils/patchRun";
import {
	approvalBlockReason,
	groupCount,
	groupForStatusValue,
	groupStatusValue,
	RUN_GROUPS,
	runListSentence,
} from "../utils/runOutcome";

const PATCHING_TABS = [
	{ id: "runs", label: "Runs & History", icon: History },
	{ id: "policies", label: "Legacy patch policies", icon: Shield },
];

const ValidatedBadge = () => (
	<span className="inline-flex items-center gap-1 px-2 py-0.5 rounded text-xs font-medium bg-amber-100 text-amber-800 dark:bg-amber-900 dark:text-amber-200">
		<AlertTriangle className="h-3 w-3" />
		Extra deps
	</span>
);

const Patching = () => {
	const [searchParams] = useSearchParams();
	const location = useLocation();
	const navigate = useNavigate();
	const clientMode = useClientMode();
	const urlTab = clientMode ? "runs" : searchParams.get("tab");
	const initialTab = urlTab === "policies" ? "policies" : "runs";
	const initialStatus = searchParams.get("status") || "";
	const initialType = searchParams.get("type") || "";
	const initialHost = clientMode ? "" : searchParams.get("host") || "";
	const [activeTab, setActiveTab] = useState(initialTab);

	useTabParam(activeTab);

	useEffect(() => {
		if (urlTab && ["runs", "policies"].includes(urlTab)) {
			setActiveTab(urlTab);
		}
	}, [urlTab]);

	const filterSearch = searchWithoutTab(location.search);
	useEffect(() => {
		const params = new URLSearchParams(filterSearch);
		setRunsFilterStatus(params.get("status") || "");
		setRunsFilterType(params.get("type") || "");
		setRunsFilterHost(clientMode ? "" : params.get("host") || "");
		setRunsPage(1);
	}, [filterSearch, clientMode]);

	const [runsFilterStatus, setRunsFilterStatus] = useState(initialStatus);
	const [runsFilterType, setRunsFilterType] = useState(initialType);
	const [runsFilterHost, setRunsFilterHost] = useState(initialHost);
	const [runsPage, setRunsPage] = useState(1);
	const [runsLimit, setRunsLimit] = useState(() => {
		if (typeof window === "undefined") return 25;
		const stored = Number(window.localStorage.getItem("patching-runs-limit"));
		return [25, 50, 100, 200].includes(stored) ? stored : 25;
	});
	const queryClient = useQueryClient();

	useEffect(() => {
		if (typeof window === "undefined") return;
		window.localStorage.setItem("patching-runs-limit", String(runsLimit));
	}, [runsLimit]);

	const dashboardQuery = useQuery(patchingDashboardQuery);
	const { data: dashboard, isLoading } = dashboardQuery;

	const runsQuery = useQuery({
		// runsLimit is in the key because the queryFn uses it; without it,
		// changing page size on page 1 serves the cached result.
		queryKey: [
			"patching-runs",
			runsFilterStatus,
			runsFilterType,
			runsFilterHost,
			runsPage,
			runsLimit,
		],
		queryFn: () =>
			patchingAPI.getRuns({
				...(runsFilterStatus ? { status: runsFilterStatus } : {}),
				...(runsFilterType ? { patch_type: runsFilterType } : {}),
				...(runsFilterHost ? { host_id: runsFilterHost } : {}),
				limit: runsLimit,
				offset: (runsPage - 1) * runsLimit,
			}),
		staleTime: 15 * 1000,
		enabled: activeTab === "runs",
	});

	const runsData = runsQuery.data;
	const runs = runsData?.runs || [];
	const runsPagination = runsData?.pagination || { total: 0, pages: 0 };

	const retryValidationMutation = useMutation({
		mutationFn: (runId) => patchingAPI.retryValidation(runId),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["patching-runs"] });
			queryClient.invalidateQueries({ queryKey: ["patching-dashboard"] });
		},
	});
	const [retryingId, setRetryingId] = useState(null);
	const [selectedRunIds, setSelectedRunIds] = useState(new Set());
	const [selectedApproveIds, setSelectedApproveIds] = useState(new Set());
	const [bulkApproveResult, setBulkApproveResult] = useState(null);

	// State for the approve wizard. Holds an array of run summaries that the
	// wizard will display in its Confirm step. Setting this to a non-empty
	// array opens the wizard; clearing it closes. One wizard for both single-
	// row and bulk approvals keeps the UI consistent.
	// Each entry shape: { runId, host, patchType, packageNames }
	const [approveWizardRuns, setApproveWizardRuns] = useState(null);
	// Approvals now happen inside the wizard, so the old per-row "Approving…"
	// spinner state is gone. We keep these as constants so the existing
	// button JSX (disabled/label branches) still compiles without being
	// touched in this refactor.
	const bulkApproving = false;
	const approvingId = null;

	const deletableStatuses = new Set(
		clientMode
			? []
			: [
					"queued",
					"pending_validation",
					"pending_approval",
					"validated",
					"approved",
					"scheduled",
				],
	);
	const deletableRuns = runs.filter((r) => deletableStatuses.has(r.status));
	const allDeletableSelected =
		deletableRuns.length > 0 &&
		deletableRuns.every((r) => selectedRunIds.has(r.id));

	const approvableStatuses = new Set(
		clientMode ? [] : ["validated", "pending_validation", "pending_approval"],
	);
	const approvableRuns = runs.filter(
		(r) =>
			approvableStatuses.has(r.status) && r.approval?.can_approve !== false,
	);
	const allApprovableSelected =
		approvableRuns.length > 0 &&
		approvableRuns.every((r) => selectedApproveIds.has(r.id));

	const deleteRunMutation = useMutation({
		mutationFn: (runId) => patchingAPI.deleteRun(runId),
		onSuccess: () => {
			queryClient.invalidateQueries({ queryKey: ["patching-runs"] });
			queryClient.invalidateQueries({ queryKey: ["patching-dashboard"] });
		},
	});
	const [deletingIds, setDeletingIds] = useState(new Set());

	const handleToggleSelect = (runId) => {
		setSelectedRunIds((prev) => {
			const next = new Set(prev);
			if (next.has(runId)) next.delete(runId);
			else next.add(runId);
			return next;
		});
	};

	const handleToggleSelectAll = () => {
		if (allDeletableSelected) {
			setSelectedRunIds(new Set());
		} else {
			setSelectedRunIds(new Set(deletableRuns.map((r) => r.id)));
		}
	};

	const handleDeleteSelected = async () => {
		const ids = [...selectedRunIds];
		setDeletingIds(new Set(ids));
		try {
			await Promise.all(ids.map((id) => deleteRunMutation.mutateAsync(id)));
			setSelectedRunIds(new Set());
		} catch (_err) {
			// Mutation error - queries will refetch; user sees updated list
		} finally {
			setDeletingIds(new Set());
		}
	};

	const handleToggleApproveSelect = (runId) => {
		setSelectedApproveIds((prev) => {
			const next = new Set(prev);
			if (next.has(runId)) next.delete(runId);
			else next.add(runId);
			return next;
		});
	};

	const handleToggleApproveSelectAll = () => {
		if (allApprovableSelected) {
			setSelectedApproveIds(new Set());
		} else {
			setSelectedApproveIds(new Set(approvableRuns.map((r) => r.id)));
		}
	};

	// Build a single wizard-row descriptor from a raw run object. The wizard
	// needs just enough context to show host name, patch type, and any
	// requested package names for confirmation.
	const buildApproveRow = (run) => ({
		runId: run.id,
		host: {
			id: run.host_id,
			friendly_name: run.hosts?.friendly_name,
			hostname: run.hosts?.hostname,
		},
		patchType: run.patch_type,
		windowsScope: run.windows_scope || null,
		macosScope: run.macos_scope || null,
		packageNames:
			Array.isArray(run.package_names) && run.package_names.length > 0
				? run.package_names
				: run.package_name
					? [run.package_name]
					: [],
	});

	// Single-row Approve / Skip & Patch: open the wizard preloaded with one
	// row. The wizard handles the actual approveRun call so the user can
	// override the policy first if they want.
	const handleApprove = (runId) => {
		const run = runs.find((r) => r.id === runId);
		if (!run) return;
		setApproveWizardRuns([buildApproveRow(run)]);
	};

	// Bulk Approve selected: open the wizard with N rows. The Confirm step
	// lets the user set a per-run policy override before approving, then
	// fires approveRun once per row.
	const handleApproveSelected = () => {
		const ids = [...selectedApproveIds];
		if (ids.length === 0) return;
		const byId = new Map(runs.map((r) => [r.id, r]));
		const rows = ids
			.map((id) => byId.get(id))
			.filter(Boolean)
			.map(buildApproveRow);
		if (rows.length === 0) return;
		setBulkApproveResult(null);
		setApproveWizardRuns(rows);
	};

	// Called by the wizard on successful approval(s). Deep-links into a
	// single immediate run; otherwise shows a short summary the user can
	// dismiss.
	const handleApproveWizardSuccess = (_mode, info) => {
		const runsOut = info?.runs || [];
		const approved = runsOut.length;
		const sourceCount = approveWizardRuns?.length || 0;
		setApproveWizardRuns(null);
		setSelectedApproveIds(new Set());
		queryClient.invalidateQueries({ queryKey: ["patching-runs"] });
		queryClient.invalidateQueries({ queryKey: ["patching-dashboard"] });
		const immediate = runsOut.filter((r) => r.immediate);
		if (immediate.length === 1 && sourceCount === 1) {
			navigate(`/patching/runs/${immediate[0].runId}`);
			return;
		}
		if (sourceCount > 1) {
			const failed = Math.max(sourceCount - approved, 0);
			setBulkApproveResult({ ok: approved, failed });
		}
	};

	const handleRetryValidation = async (runId) => {
		setRetryingId(runId);
		try {
			await retryValidationMutation.mutateAsync(runId);
		} finally {
			setRetryingId(null);
		}
	};

	const header = (
		<PageHeader
			tabs={
				!clientMode && (
					<HeaderTabs
						tabs={PATCHING_TABS}
						active={activeTab}
						onChange={setActiveTab}
						label="Patching sections"
					/>
				)
			}
		/>
	);

	if (isLoading) {
		return (
			<>
				{header}
				<div className="flex items-center justify-center h-64">
					<div className="animate-spin rounded-full h-8 w-8 border-b-2 border-primary-500"></div>
				</div>
			</>
		);
	}

	const summary = dashboard?.summary || {};

	return (
		<div className="space-y-6">
			{header}

			<LoadError query={dashboardQuery} what="the patching figures" compact />

			<PatchingStats
				summary={summary}
				failed={failedToLoad(dashboardQuery)}
				showPolicies={!clientMode}
			/>

			{activeTab === "runs" && (
				<RunsTab
					groupCounts={runsFilterHost ? undefined : dashboard?.run_groups}
					runsQuery={runsQuery}
					runs={runs}
					runsPage={runsPage}
					setRunsPage={setRunsPage}
					runsLimit={runsLimit}
					setRunsLimit={setRunsLimit}
					runsPagination={runsPagination}
					runsFilterStatus={runsFilterStatus}
					setRunsFilterStatus={setRunsFilterStatus}
					runsFilterType={runsFilterType}
					setRunsFilterType={setRunsFilterType}
					runsFilterHost={runsFilterHost}
					setRunsFilterHost={setRunsFilterHost}
					selectedRunIds={selectedRunIds}
					setSelectedRunIds={setSelectedRunIds}
					selectedApproveIds={selectedApproveIds}
					setSelectedApproveIds={setSelectedApproveIds}
					deletableStatuses={deletableStatuses}
					deletableRuns={deletableRuns}
					allDeletableSelected={allDeletableSelected}
					approvableStatuses={approvableStatuses}
					approvableRuns={approvableRuns}
					allApprovableSelected={allApprovableSelected}
					handleToggleSelect={handleToggleSelect}
					handleToggleSelectAll={handleToggleSelectAll}
					handleToggleApproveSelect={handleToggleApproveSelect}
					handleToggleApproveSelectAll={handleToggleApproveSelectAll}
					handleDeleteSelected={handleDeleteSelected}
					handleApproveSelected={handleApproveSelected}
					handleApprove={handleApprove}
					handleRetryValidation={handleRetryValidation}
					retryingId={retryingId}
					approvingId={approvingId}
					deletingIds={deletingIds}
					bulkApproving={bulkApproving}
					bulkApproveResult={bulkApproveResult}
					setBulkApproveResult={setBulkApproveResult}
				/>
			)}
			{activeTab === "policies" && <PoliciesTab />}

			{/* Flow 7: Approve wizard - single-row Approve/Skip & Patch and
			    bulk Approve selected both route through here. Step 3 only
			    (no host selection, no validation) so the user can just set
			    a policy override per row and confirm. */}
			{approveWizardRuns && approveWizardRuns.length > 0 && (
				<PatchWizard
					isOpen
					onClose={() => setApproveWizardRuns(null)}
					mode="approve"
					patchType="patch_package"
					packageNames={[]}
					lockHosts
					lockPackages
					presetHosts={approveWizardRuns.map((r) => r.host)}
					validationRunIds={approveWizardRuns.map((r) => r.runId)}
					packagesByRun={Object.fromEntries(
						approveWizardRuns.map((r) => [r.runId, r.packageNames]),
					)}
					patchTypeByRun={Object.fromEntries(
						approveWizardRuns.map((r) => [r.runId, r.patchType]),
					)}
					windowsScopeByRun={Object.fromEntries(
						approveWizardRuns
							.filter((r) => r.windowsScope)
							.map((r) => [r.runId, r.windowsScope]),
					)}
					macosScopeByRun={Object.fromEntries(
						approveWizardRuns
							.filter((r) => r.macosScope)
							.map((r) => [r.runId, r.macosScope]),
					)}
					onSuccess={handleApproveWizardSuccess}
				/>
			)}
		</div>
	);
};

/* ───────────────────── Runs & History Tab ───────────────────── */

const STATUS_OPTIONS = [
	{ value: "", label: "All statuses" },
	{ value: "active", label: "Active (queued, validating or running)" },
	{ value: "queued", label: "Queued" },
	{ value: "pending_validation", label: "Pending validation" },
	{ value: "pending_approval", label: "Pending approval" },
	{ value: "validated", label: "Validated (awaiting approval)" },
	{ value: "approved", label: "Approved" },
	{ value: "scheduled", label: "Scheduled" },
	{ value: "running", label: "Running" },
	{ value: "completed", label: "Completed" },
	{ value: "failed", label: "Failed" },
	{ value: "cancelled", label: "Cancelled" },
	{ value: "timed_out", label: "Timed out" },
	{ value: "agent_disconnected", label: "Agent disconnected" },
	{ value: "declined", label: "Declined" },
];

const TYPE_OPTIONS = [
	{ value: "", label: "All types" },
	{ value: "patch_all", label: "Patch all" },
	{ value: "patch_package", label: "Patch package" },
];

function RunSentence({ run, className = "" }) {
	const sentence = runListSentence(
		useClientMode() ? { ...run, approval: null } : run,
	);
	if (!sentence) return null;
	return (
		<p
			className={`text-xs text-secondary-600 dark:text-secondary-300 break-words ${className}`}
		>
			{sentence}
		</p>
	);
}

function RunGroupChips({ counts, value, onChange }) {
	const active = groupForStatusValue(value);
	const activeId = value ? active?.id || "custom" : "all";
	const seg = useGlassSegmented([activeId]);
	const chips = [
		{ id: "all", label: "All", value: "" },
		...RUN_GROUPS.map((g) => ({
			id: g.id,
			label: g.label,
			value: groupStatusValue(g),
			count: groupCount(g, counts),
		})),
	];
	return (
		<div className="p-3 sm:p-4 border-b border-secondary-200 dark:border-secondary-600">
			<fieldset
				ref={seg.ref}
				aria-label="Show runs"
				className="flex flex-wrap gap-1 glass-segmented border-0 p-0 m-0 min-w-0"
				data-tone="soft"
			>
				{seg.indicator}
				{chips.map((c) => {
					const pressed = c.id === activeId;
					return (
						<button
							key={c.id}
							type="button"
							aria-pressed={pressed}
							onClick={() => onChange(c.value)}
							className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md text-sm min-h-[44px] md:min-h-0 transition-colors ${
								pressed
									? "bg-primary-100 text-primary-800 dark:bg-primary-900/40 dark:text-white font-medium"
									: "text-secondary-600 hover:bg-secondary-100 dark:text-secondary-300 dark:hover:bg-secondary-700"
							}`}
						>
							{c.label}
							{c.count > 0 && (
								<span className="tabular-nums text-xs text-secondary-500 dark:text-secondary-400">
									{c.count}
								</span>
							)}
						</button>
					);
				})}
			</fieldset>
		</div>
	);
}

/**
 * Inline row-action buttons shared between mobile cards and desktop rows.
 * Rendered with compact size for desktop, full-width-friendly size for mobile.
 */
function RunRowActions({
	run,
	onApprove,
	onRetry,
	retryingId,
	approvingId,
	size = "sm",
}) {
	const isMobile = size === "md";
	const baseBtn = isMobile
		? "inline-flex items-center justify-center gap-1.5 text-sm px-3 py-2 rounded-md min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
		: "inline-flex items-center gap-1 text-xs px-2 py-1 rounded disabled:opacity-50 disabled:cursor-not-allowed";
	const iconSize = isMobile ? "h-4 w-4" : "h-3 w-3";
	const status = useClientMode() ? null : run.status;
	const blocked = status && approvalBlockReason(run.approval);

	return (
		<>
			{blocked && (
				<span
					className="text-xs text-secondary-500 dark:text-secondary-400 whitespace-normal"
					title={blocked}
				>
					{run.approval?.reason === "approver_is_requester"
						? "Needs another approver"
						: "Cannot approve"}
				</span>
			)}
			{status === "pending_validation" && (
				<>
					<button
						type="button"
						onClick={() => onRetry(run.id)}
						disabled={retryingId === run.id}
						className={`${baseBtn} border border-secondary-300 dark:border-secondary-600 text-secondary-700 dark:text-secondary-200 hover:bg-secondary-100 dark:hover:bg-secondary-700`}
						title="Re-queue validation (host may have been offline)"
					>
						<RefreshCw
							className={`${iconSize} ${retryingId === run.id ? "animate-spin" : ""}`}
						/>
						Retry
					</button>
					{!blocked && (
						<button
							type="button"
							onClick={() => onApprove(run.id)}
							disabled={approvingId === run.id}
							className={`${baseBtn} bg-amber-600 hover:bg-amber-700 text-white`}
							title="Skip validation and patch immediately"
						>
							{approvingId === run.id ? (
								<RefreshCw className={`${iconSize} animate-spin`} />
							) : (
								<PlayCircle className={iconSize} />
							)}
							Skip & Patch
						</button>
					)}
				</>
			)}
			{status === "pending_approval" && !blocked && (
				<button
					type="button"
					onClick={() => onApprove(run.id)}
					disabled={approvingId === run.id}
					className={`${baseBtn} bg-primary-600 hover:bg-primary-700 text-white`}
					title="Approve and queue this run for execution"
				>
					{approvingId === run.id ? (
						<RefreshCw className={`${iconSize} animate-spin`} />
					) : (
						<PlayCircle className={iconSize} />
					)}
					Approve
				</button>
			)}
			{status === "validated" && !blocked && (
				<button
					type="button"
					onClick={() => onApprove(run.id)}
					disabled={approvingId === run.id}
					className={`${baseBtn} bg-primary-600 hover:bg-primary-700 text-white`}
					title="Approve this validated run to proceed with patching"
				>
					{approvingId === run.id ? (
						<RefreshCw className={`${iconSize} animate-spin`} />
					) : (
						<PlayCircle className={iconSize} />
					)}
					Approve
				</button>
			)}
			<Link
				to={`/patching/runs/${run.id}`}
				className={
					isMobile
						? "btn-outline gap-1.5 px-3 min-h-[44px]"
						: "text-primary-600 dark:text-primary-400 hover:underline text-sm px-2"
				}
			>
				View
			</Link>
		</>
	);
}

function RunsTab({
	groupCounts,
	runsQuery,
	runs,
	runsPage,
	setRunsPage,
	runsLimit,
	setRunsLimit,
	runsPagination,
	runsFilterStatus,
	setRunsFilterStatus,
	runsFilterType,
	setRunsFilterType,
	runsFilterHost,
	setRunsFilterHost,
	selectedRunIds,
	setSelectedRunIds,
	selectedApproveIds,
	setSelectedApproveIds,
	deletableStatuses,
	deletableRuns,
	allDeletableSelected,
	approvableStatuses,
	approvableRuns,
	allApprovableSelected,
	handleToggleSelect,
	handleToggleSelectAll,
	handleToggleApproveSelect,
	handleToggleApproveSelectAll,
	handleDeleteSelected,
	handleApproveSelected,
	handleApprove,
	handleRetryValidation,
	retryingId,
	approvingId,
	deletingIds,
	bulkApproving,
	bulkApproveResult,
	setBulkApproveResult,
}) {
	const totalRuns = runsPagination.total || 0;
	const totalPages = Math.max(runsPagination.pages || 0, 1);
	const rangeStart = totalRuns === 0 ? 0 : (runsPage - 1) * runsLimit + 1;
	const rangeEnd = Math.min(runsPage * runsLimit, totalRuns);
	const hasFilters = Boolean(
		runsFilterStatus || runsFilterType || runsFilterHost,
	);
	const hasSelection = selectedRunIds.size > 0 || selectedApproveIds.size > 0;
	const clientMode = useClientMode();

	return (
		<div className="mt-4 space-y-4">
			{/* Bulk-approve result banner */}
			{bulkApproveResult && (
				<div className="flex items-center justify-between gap-2 px-3 py-2 rounded-lg border border-secondary-200 dark:border-secondary-600 bg-secondary-50 dark:bg-secondary-800 text-sm">
					<div className="flex items-center gap-2 flex-wrap">
						{bulkApproveResult.failed === 0 ? (
							<CheckCircle className="h-4 w-4 text-green-600 flex-shrink-0" />
						) : (
							<AlertTriangle className="h-4 w-4 text-amber-600 flex-shrink-0" />
						)}
						<span className="text-secondary-800 dark:text-secondary-200">
							Approved {bulkApproveResult.ok}
							{bulkApproveResult.failed > 0
								? `, ${bulkApproveResult.failed} failed`
								: ""}
						</span>
					</div>
					<button
						type="button"
						onClick={() => setBulkApproveResult(null)}
						className="text-secondary-500 hover:text-secondary-700 dark:text-white/70 dark:hover:text-white"
						aria-label="Dismiss"
					>
						<X className="h-4 w-4" />
					</button>
				</div>
			)}

			{!clientMode && (
				<RunsNeedYou
					onShowGroup={(group) => {
						setRunsFilterStatus(groupStatusValue(group));
						setRunsPage(1);
					}}
				/>
			)}

			{/* Card containing filters + table/cards + pagination */}
			<div className="card">
				<RunGroupChips
					counts={groupCounts}
					value={runsFilterStatus}
					onChange={(value) => {
						setRunsFilterStatus(value);
						setRunsPage(1);
					}}
				/>
				{/* Filter bar (§5.1) */}
				<div className="p-3 sm:p-4 border-b border-secondary-200 dark:border-secondary-600">
					<div className="flex flex-col sm:flex-row sm:items-center gap-3">
						<div className="flex-1 min-w-0">
							<label
								htmlFor="patching-runs-filter-status"
								className="block text-xs font-medium text-secondary-500 dark:text-white/80 mb-1 uppercase tracking-wider"
							>
								Status
							</label>
							<div className="relative">
								<select
									id="patching-runs-filter-status"
									value={
										STATUS_OPTIONS.some((o) => o.value === runsFilterStatus)
											? runsFilterStatus
											: ""
									}
									onChange={(e) => {
										setRunsFilterStatus(e.target.value);
										setRunsPage(1);
									}}
									className="appearance-none w-full pl-3 pr-8 py-2.5 sm:py-2 min-h-[44px] sm:min-h-0 border border-secondary-300 dark:border-secondary-600 rounded-lg focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm"
								>
									{STATUS_OPTIONS.map((opt) => (
										<option key={opt.value} value={opt.value}>
											{opt.label}
										</option>
									))}
								</select>
								<ChevronDown className="absolute right-2 top-1/2 -translate-y-1/2 h-4 w-4 text-secondary-400 pointer-events-none" />
							</div>
						</div>
						<div className="flex-1 min-w-0">
							<label
								htmlFor="patching-runs-filter-type"
								className="block text-xs font-medium text-secondary-500 dark:text-white/80 mb-1 uppercase tracking-wider"
							>
								Type
							</label>
							<div className="relative">
								<select
									id="patching-runs-filter-type"
									value={runsFilterType}
									onChange={(e) => {
										setRunsFilterType(e.target.value);
										setRunsPage(1);
									}}
									className="appearance-none w-full pl-3 pr-8 py-2.5 sm:py-2 min-h-[44px] sm:min-h-0 border border-secondary-300 dark:border-secondary-600 rounded-lg focus:ring-2 focus:ring-primary-500 focus:border-primary-500 bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm"
								>
									{TYPE_OPTIONS.map((opt) => (
										<option key={opt.value} value={opt.value}>
											{opt.label}
										</option>
									))}
								</select>
								<ChevronDown className="absolute right-2 top-1/2 -translate-y-1/2 h-4 w-4 text-secondary-400 pointer-events-none" />
							</div>
						</div>
						{!clientMode && (
							<RunsHostFilter
								value={runsFilterHost}
								onChange={(id) => {
									setRunsFilterHost(id);
									setRunsPage(1);
								}}
							/>
						)}
						{hasFilters && (
							<div className="flex items-end">
								<button
									type="button"
									onClick={() => {
										setRunsFilterStatus("");
										setRunsFilterType("");
										setRunsFilterHost("");
										setRunsPage(1);
									}}
									className="btn-outline min-h-[44px] sm:min-h-0 text-sm"
								>
									Clear filters
								</button>
							</div>
						)}
					</div>
				</div>

				{/* Empty states (§14) */}
				{failedToLoad(runsQuery) ? (
					<div className="p-4">
						<LoadError query={runsQuery} what="the patch runs" />
					</div>
				) : runs.length === 0 ? (
					<div className="p-4">
						{hasFilters ? (
							<div className="text-center py-8">
								<Search className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
								<p className="text-secondary-500 dark:text-white">
									No runs match your filters
								</p>
								<p className="text-sm text-secondary-400 dark:text-white mt-2">
									Try adjusting the filters to see more results
								</p>
							</div>
						) : (
							<div className="text-center py-8">
								<History className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
								<p className="text-secondary-500 dark:text-white">
									No patch runs yet
								</p>
								<p className="text-sm text-secondary-400 dark:text-white mt-2">
									{clientMode
										? "Patch runs on your hosts will appear here"
										: "Patch runs started from host detail pages or the Packages page will appear here"}
								</p>
							</div>
						)}
					</div>
				) : (
					<>
						{/* Mobile cards (§20.2) */}
						<div className="md:hidden p-3 space-y-3">
							{(deletableRuns.length > 0 || approvableRuns.length > 0) && (
								<div className="flex flex-wrap gap-x-4">
									{deletableRuns.length > 0 && (
										<MobileSelectAll
											checked={allDeletableSelected}
											onToggle={handleToggleSelectAll}
											label="Select all deletable runs"
											checkedLabel="Deselect deletable runs"
											tone="danger"
										/>
									)}
									{approvableRuns.length > 0 && (
										<MobileSelectAll
											checked={allApprovableSelected}
											onToggle={handleToggleApproveSelectAll}
											label="Select all approvable runs"
											checkedLabel="Deselect approvable runs"
										/>
									)}
								</div>
							)}
							{runs.map((run) => {
								const isDeletable = deletableStatuses.has(run.status);
								const isApprovable =
									approvableStatuses.has(run.status) &&
									run.approval?.can_approve !== false;
								const isSelectedForDelete = selectedRunIds.has(run.id);
								const isSelectedForApprove = selectedApproveIds.has(run.id);
								const hasExtraDeps = hasExtraDependencies(run);
								const hostLabel =
									run.hosts?.friendly_name ||
									run.hosts?.hostname ||
									run.host_id;
								return (
									<div
										key={run.id}
										className={`card p-4 space-y-3 ${
											isSelectedForDelete
												? "ring-2 ring-danger-500"
												: isSelectedForApprove
													? "ring-2 ring-primary-500"
													: ""
										}`}
									>
										<div className="flex items-start justify-between gap-3">
											<div className="min-w-0 flex-1">
												<div className="flex items-center gap-2 text-base font-semibold text-secondary-900 dark:text-white truncate">
													<Server className="h-4 w-4 text-secondary-400 shrink-0" />
													<span className="truncate">{hostLabel}</span>
												</div>
												<div className="mt-1">
													<CompactPackageSummary run={run} />
												</div>
											</div>
											<div className="flex items-center gap-1 shrink-0">
												{isDeletable && (
													<button
														type="button"
														onClick={() => handleToggleSelect(run.id)}
														className="min-w-[44px] min-h-[44px] flex items-center justify-center"
														title="Select for delete"
														aria-label="Select for delete"
													>
														{isSelectedForDelete ? (
															<CheckSquare className="h-5 w-5 text-danger-600" />
														) : (
															<Square className="h-5 w-5 text-secondary-400" />
														)}
													</button>
												)}
												{isApprovable && (
													<button
														type="button"
														onClick={() => handleToggleApproveSelect(run.id)}
														className="min-w-[44px] min-h-[44px] flex items-center justify-center"
														title="Select for approve"
														aria-label="Select for approve"
													>
														{isSelectedForApprove ? (
															<CheckSquare className="h-5 w-5 text-primary-600" />
														) : (
															<Square className="h-5 w-5 text-secondary-400" />
														)}
													</button>
												)}
											</div>
										</div>

										<div className="flex items-center gap-1.5 flex-wrap">
											<PatchRunStatusBadge run={run} />
											{hasExtraDeps && <ValidatedBadge />}
										</div>
										<RunSentence run={run} />

										<div className="grid grid-cols-2 gap-2 text-xs text-secondary-500 dark:text-secondary-400 pt-2 border-t border-secondary-200 dark:border-secondary-600">
											<div className="min-w-0" hidden={clientMode}>
												<div className="uppercase tracking-wider text-[10px] mb-0.5">
													Initiated by
												</div>
												<div className="flex items-center gap-1 text-secondary-700 dark:text-white truncate">
													{run.triggered_by_username ? (
														<>
															<User className="h-3.5 w-3.5 shrink-0" />
															<span className="truncate">
																{run.triggered_by_username}
															</span>
														</>
													) : (
														<span>-</span>
													)}
												</div>
												<RunApiCredential run={run} />
											</div>
											<div className="min-w-0">
												<div className="uppercase tracking-wider text-[10px] mb-0.5">
													Started
												</div>
												<div className="text-secondary-700 dark:text-white truncate">
													{formatDate(run.created_at)}
												</div>
											</div>
											{run.completed_at && (
												<div className="min-w-0 col-span-2">
													<div className="uppercase tracking-wider text-[10px] mb-0.5">
														Completed
													</div>
													<div className="text-secondary-700 dark:text-white truncate">
														{formatDate(run.completed_at)}
													</div>
												</div>
											)}
										</div>

										<div className="flex flex-wrap items-center gap-2 pt-2 border-t border-secondary-200 dark:border-secondary-600">
											<RunRowActions
												run={run}
												onApprove={handleApprove}
												onRetry={handleRetryValidation}
												retryingId={retryingId}
												approvingId={approvingId}
												size="md"
											/>
										</div>
									</div>
								);
							})}
						</div>

						{/* Desktop table (§4.1) */}
						<TableShell className="hidden md:block">
							<table className="min-w-full w-full divide-y divide-secondary-200 dark:divide-secondary-600 table-auto">
								<thead className="bg-secondary-50 dark:bg-secondary-700 sticky top-0 z-10">
									<tr>
										<th
											scope="col"
											hidden={clientMode}
											className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white w-10"
										>
											{deletableRuns.length > 0 ? (
												<button
													type="button"
													onClick={handleToggleSelectAll}
													className="flex items-center text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-200"
													title="Select all deletable runs"
													aria-label="Select all deletable runs"
												>
													{allDeletableSelected ? (
														<CheckSquare className="h-4 w-4 text-danger-600" />
													) : (
														<Square className="h-4 w-4" />
													)}
												</button>
											) : null}
										</th>
										<th
											scope="col"
											hidden={clientMode}
											className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white w-10"
										>
											{approvableRuns.length > 0 ? (
												<button
													type="button"
													onClick={handleToggleApproveSelectAll}
													className="flex items-center text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-200"
													title="Select all approvable runs"
													aria-label="Select all approvable runs"
												>
													{allApprovableSelected ? (
														<CheckSquare className="h-4 w-4 text-primary-600" />
													) : (
														<Square className="h-4 w-4" />
													)}
												</button>
											) : null}
										</th>
										<th
											scope="col"
											className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white"
										>
											Host
										</th>
										<th
											scope="col"
											className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white"
										>
											Type
										</th>
										<th
											scope="col"
											className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap"
										>
											Status
										</th>
										<th
											scope="col"
											hidden={clientMode}
											className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap"
										>
											Initiated by
										</th>
										<th
											scope="col"
											className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap"
										>
											Started
										</th>
										<th
											scope="col"
											className="px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap"
										>
											Completed
										</th>
										<th
											scope="col"
											className="px-3 sm:px-4 py-2 text-right text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap"
										>
											Actions
										</th>
									</tr>
								</thead>
								<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
									{runs.map((run) => {
										const isDeletable = deletableStatuses.has(run.status);
										const isApprovable =
											approvableStatuses.has(run.status) &&
											run.approval?.can_approve !== false;
										const isSelectedForDelete = selectedRunIds.has(run.id);
										const isSelectedForApprove = selectedApproveIds.has(run.id);
										const isSelected =
											isSelectedForDelete || isSelectedForApprove;
										const hasExtraDeps = hasExtraDependencies(run);
										const hostLabel =
											run.hosts?.friendly_name ||
											run.hosts?.hostname ||
											run.host_id;
										return (
											<tr
												key={run.id}
												className={`transition-colors ${
													isSelected ? "row-selected" : "row-hover"
												}`}
											>
												<td
													hidden={clientMode}
													className="px-3 sm:px-4 py-2 whitespace-nowrap w-10"
												>
													{isDeletable ? (
														<button
															type="button"
															onClick={() => handleToggleSelect(run.id)}
															className="flex items-center text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-200"
															title="Select for delete"
															aria-label="Select for delete"
														>
															{isSelectedForDelete ? (
																<CheckSquare className="h-4 w-4 text-danger-600" />
															) : (
																<Square className="h-4 w-4" />
															)}
														</button>
													) : null}
												</td>
												<td
													hidden={clientMode}
													className="px-3 sm:px-4 py-2 whitespace-nowrap w-10"
												>
													{isApprovable ? (
														<button
															type="button"
															onClick={() => handleToggleApproveSelect(run.id)}
															className="flex items-center text-secondary-400 hover:text-secondary-600 dark:hover:text-secondary-200"
															title="Select for approve"
															aria-label="Select for approve"
														>
															{isSelectedForApprove ? (
																<CheckSquare className="h-4 w-4 text-primary-600" />
															) : (
																<Square className="h-4 w-4" />
															)}
														</button>
													) : null}
												</td>
												<td className="px-3 sm:px-4 py-2 text-sm text-secondary-900 dark:text-white min-w-0">
													<div
														className="truncate max-w-[220px]"
														title={hostLabel}
													>
														{hostLabel}
													</div>
												</td>
												<td className="px-3 sm:px-4 py-2 text-sm text-secondary-900 dark:text-white min-w-0">
													<div className="min-w-0 max-w-[320px] overflow-hidden">
														<CompactPackageSummary run={run} />
													</div>
												</td>
												<td className="px-3 sm:px-4 py-2 whitespace-nowrap">
													<div className="flex items-center gap-1.5">
														<PatchRunStatusBadge run={run} />
														{hasExtraDeps && <ValidatedBadge />}
													</div>
													<RunSentence
														run={run}
														className="mt-1 max-w-[280px] whitespace-normal"
													/>
												</td>
												<td
													hidden={clientMode}
													className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-600 dark:text-secondary-400"
												>
													{run.triggered_by_username ? (
														<span className="inline-flex items-center gap-1">
															<User className="h-4 w-4" />
															{run.triggered_by_username}
														</span>
													) : (
														"-"
													)}
													<RunApiCredential
														run={run}
														className="max-w-[16rem]"
													/>
												</td>
												<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-600 dark:text-secondary-400">
													{formatDate(run.created_at)}
												</td>
												<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-sm text-secondary-600 dark:text-secondary-400">
													{run.completed_at
														? formatDate(run.completed_at)
														: "-"}
												</td>
												<td className="px-3 sm:px-4 py-2 whitespace-nowrap text-right">
													<div className="flex items-center justify-end gap-2">
														<RunRowActions
															run={run}
															onApprove={handleApprove}
															onRetry={handleRetryValidation}
															retryingId={retryingId}
															approvingId={approvingId}
															size="sm"
														/>
													</div>
												</td>
											</tr>
										);
									})}
								</tbody>
							</table>
						</TableShell>
					</>
				)}

				{/* Pagination (§6.1) */}
				{totalRuns > 0 && (
					<div className="flex flex-col sm:flex-row items-start sm:items-center justify-between gap-3 px-3 sm:px-4 py-3 border-t border-secondary-200 dark:border-secondary-600">
						<div className="flex flex-wrap items-center gap-3 sm:gap-4">
							<div className="flex items-center gap-2">
								<label
									htmlFor="patching-runs-page-size"
									className="text-sm text-secondary-700 dark:text-white"
								>
									Rows per page:
								</label>
								<select
									id="patching-runs-page-size"
									value={runsLimit}
									onChange={(e) => {
										setRunsLimit(Number(e.target.value));
										setRunsPage(1);
									}}
									className="text-sm border border-secondary-300 dark:border-secondary-600 rounded px-2 py-1 bg-white dark:bg-secondary-700 text-secondary-900 dark:text-white"
								>
									<option value={25}>25</option>
									<option value={50}>50</option>
									<option value={100}>100</option>
									<option value={200}>200</option>
								</select>
							</div>
							<span className="text-sm text-secondary-700 dark:text-white">
								{rangeStart}-{rangeEnd} of {totalRuns}
							</span>
						</div>
						<div className="flex items-center gap-2">
							<button
								type="button"
								disabled={runsPage <= 1}
								onClick={() => setRunsPage((p) => Math.max(1, p - 1))}
								className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-600 text-secondary-600 dark:text-white disabled:opacity-50 disabled:cursor-not-allowed"
								aria-label="Previous page"
							>
								<ChevronLeft className="h-4 w-4" />
							</button>
							<span className="text-sm text-secondary-700 dark:text-white">
								Page {runsPage} of {totalPages}
							</span>
							<button
								type="button"
								disabled={runsPage >= totalPages}
								onClick={() => setRunsPage((p) => p + 1)}
								className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-600 text-secondary-600 dark:text-white disabled:opacity-50 disabled:cursor-not-allowed"
								aria-label="Next page"
							>
								<ChevronRight className="h-4 w-4" />
							</button>
						</div>
					</div>
				)}
			</div>
			<BulkActionBar
				open={hasSelection}
				summary={[
					selectedApproveIds.size > 0 &&
						`${selectedApproveIds.size} to approve`,
					selectedRunIds.size > 0 && `${selectedRunIds.size} to delete`,
				]
					.filter(Boolean)
					.join(", ")}
				onClear={() => {
					setSelectedRunIds(new Set());
					setSelectedApproveIds(new Set());
				}}
				label="Bulk run actions"
			>
				{selectedApproveIds.size > 0 && (
					<button
						type="button"
						onClick={handleApproveSelected}
						disabled={bulkApproving}
						aria-label={`Approve ${selectedApproveIds.size} selected ${selectedApproveIds.size === 1 ? "run" : "runs"}`}
						className="btn-primary flex items-center gap-1.5 px-3 min-h-[44px] sm:min-h-[36px] text-sm"
					>
						{bulkApproving ? (
							<RefreshCw className="h-4 w-4 flex-shrink-0 animate-spin" />
						) : (
							<CheckCircle className="h-4 w-4 flex-shrink-0" />
						)}
						<span className="hidden sm:inline">
							{bulkApproving ? "Approving…" : "Approve"}{" "}
							{selectedApproveIds.size}
						</span>
					</button>
				)}
				{selectedRunIds.size > 0 && (
					<button
						type="button"
						onClick={handleDeleteSelected}
						disabled={deletingIds.size > 0}
						aria-label={`Delete ${selectedRunIds.size} selected ${selectedRunIds.size === 1 ? "run" : "runs"}`}
						className="btn-danger flex items-center gap-1.5 px-3 min-h-[44px] sm:min-h-[36px] text-sm"
					>
						<Trash2 className="h-4 w-4 flex-shrink-0" />
						<span className="hidden sm:inline">
							Delete {selectedRunIds.size}
						</span>
					</button>
				)}
			</BulkActionBar>
		</div>
	);
}

/* ───────────────────── Policies Tab ───────────────────── */

const delay_type_labels = {
	immediate: "Immediate",
	delayed: "Delayed",
	fixed_time: "Fixed time",
};

function PoliciesTab() {
	const { settings } = useSettings();
	const orgTimezone = settings?.timezone || "UTC";
	const [expandedPolicyId, setExpandedPolicyId] = useState(null);

	const policiesQuery = useQuery({
		queryKey: ["patching-policies"],
		queryFn: () => patchingAPI.getPolicies(),
	});

	const { data: policies = [], isLoading } = policiesQuery;

	const { data: hostGroups = [] } = useQuery({
		queryKey: ["hostGroups"],
		queryFn: () => hostGroupsAPI.list().then((res) => res.data),
	});

	const { data: hostsData } = useQuery({
		// Distinct key: other pages cache the default first-page response under
		// "hosts-list", and the exclusion picker intersects this with group
		// membership, so a truncated page renders as "nothing left to exclude".
		queryKey: ["hosts-list", "all"],
		queryFn: () => adminHostsAPI.list({ all: true }).then((res) => res.data),
	});
	const hosts = hostsData?.data || [];

	const formatSchedule = (policy) => {
		const label =
			delay_type_labels[policy.patch_delay_type] || policy.patch_delay_type;
		if (policy.patch_delay_type === "delayed" && policy.delay_minutes != null) {
			return `${label} (${policy.delay_minutes} min)`;
		}
		if (policy.patch_delay_type === "fixed_time" && policy.fixed_time_utc) {
			return `${label} at ${policy.fixed_time_utc} (${orgTimezone})`;
		}
		return label;
	};

	return (
		<div className="mt-4 space-y-4">
			<div className="card p-4 border-l-4 border-l-primary-500">
				<p className="text-sm text-secondary-700 dark:text-secondary-200">
					These are the patch policies from before Host Policies. They were
					copied into Host Policies on upgrade and are kept read-only for one
					release so past runs keep their policy names. Manage patch schedules
					in{" "}
					<Link
						to="/policies"
						className="font-medium text-primary-600 hover:underline dark:text-primary-400"
					>
						Host Policies
					</Link>
					.
				</p>
			</div>
			<div className="flex items-center justify-between">
				<p className="text-sm text-secondary-600 dark:text-secondary-400">
					What each legacy policy did and where it applied.
				</p>
			</div>

			<div className="card p-4 md:p-6">
				{isLoading ? (
					<div className="p-8 text-center text-secondary-500">Loading...</div>
				) : failedToLoad(policiesQuery) ? (
					<LoadError query={policiesQuery} what="the legacy policies" />
				) : policies.length === 0 ? (
					<div className="p-8 text-center text-secondary-500">
						No legacy patch policies.
					</div>
				) : (
					<TableShell>
						<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
							<thead className="bg-secondary-50 dark:bg-secondary-700">
								<tr>
									<th
										scope="col"
										className="px-4 py-3 text-left text-xs font-medium text-secondary-500 dark:text-white"
									>
										Name
									</th>
									<th
										scope="col"
										className="px-4 py-3 text-left text-xs font-medium text-secondary-500 dark:text-white"
									>
										Description
									</th>
									<th
										scope="col"
										className="px-4 py-3 text-left text-xs font-medium text-secondary-500 dark:text-white"
									>
										Schedule
									</th>
									<th
										scope="col"
										className="px-4 py-3 text-left text-xs font-medium text-secondary-500 dark:text-white"
									>
										Assignments
									</th>
								</tr>
							</thead>
							<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
								{policies.map((policy) => (
									<Fragment key={policy.id}>
										<tr className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors">
											<td className="px-4 py-3 whitespace-nowrap text-sm font-medium text-secondary-900 dark:text-white">
												{policy.name}
											</td>
											<td className="px-4 py-3 text-sm text-secondary-600 dark:text-secondary-400 max-w-xs truncate">
												{policy.description || "-"}
											</td>
											<td className="px-4 py-3 whitespace-nowrap text-sm text-secondary-600 dark:text-secondary-400">
												<span className="inline-flex items-center gap-1">
													<Clock className="h-3.5 w-3.5" />
													{formatSchedule(policy)}
												</span>
											</td>
											<td className="px-4 py-3 whitespace-nowrap text-sm">
												<button
													type="button"
													onClick={() =>
														setExpandedPolicyId(
															expandedPolicyId === policy.id ? null : policy.id,
														)
													}
													className="text-primary-600 dark:text-primary-400 hover:underline"
												>
													{expandedPolicyId === policy.id
														? "Hide"
														: `${policy._count?.assignments ?? 0} assignment(s)`}
												</button>
											</td>
										</tr>
										{expandedPolicyId === policy.id && (
											<tr key={`${policy.id}-assignments`}>
												<td colSpan={4} className="p-0">
													<PolicyAssignments
														policy={policy}
														hosts={hosts}
														hostGroups={hostGroups}
													/>
												</td>
											</tr>
										)}
									</Fragment>
								))}
							</tbody>
						</table>
					</TableShell>
				)}
			</div>
		</div>
	);
}

/* ───────────────── Policy Assignments (inline) ───────────────── */

function PolicyAssignments({ policy, hosts, hostGroups }) {
	const {
		data: fullPolicy,
		isPending: policyPending,
		isError: policyError,
	} = useQuery({
		queryKey: ["patching-policy", policy.id],
		queryFn: () => patchingAPI.getPolicyById(policy.id),
		enabled: !!policy.id,
	});

	const assignments = fullPolicy?.assignments || [];
	const exclusions = fullPolicy?.exclusions || [];

	const getTargetLabel = (a) => {
		if (a.target_type === "host") {
			const h = hosts.find((x) => x.id === a.target_id);
			return h?.friendly_name || h?.hostname || a.target_id;
		}
		const g = hostGroups.find((x) => x.id === a.target_id);
		return g?.name || a.target_id;
	};

	return (
		<div className="px-4 pb-4 pt-3 bg-secondary-50 dark:bg-secondary-900/50 border-t border-secondary-200 dark:border-secondary-600">
			<div className="space-y-3">
				<div className="flex items-center gap-2 text-sm font-medium text-secondary-700 dark:text-secondary-300">
					<Users className="h-4 w-4" />
					Applied to
				</div>
				{policyPending ? (
					<p className="text-sm text-secondary-500 dark:text-secondary-400">
						Loading assignments...
					</p>
				) : policyError && !fullPolicy ? (
					<p className="text-sm text-danger-600 dark:text-danger-400">
						Could not load this policy's assignments.
					</p>
				) : assignments.length === 0 ? (
					<p className="text-sm text-secondary-500">No assignments.</p>
				) : (
					<ul className="flex flex-wrap gap-2">
						{assignments.map((a) => (
							<li
								key={a.id}
								className="inline-flex items-center gap-1 px-2 py-1 rounded bg-secondary-200 dark:bg-secondary-700 text-sm"
							>
								{a.target_type === "host" ? (
									<Server className="h-3 w-3" />
								) : (
									<Users className="h-3 w-3" />
								)}
								{getTargetLabel(a)}
							</li>
						))}
					</ul>
				)}

				<div className="flex items-center gap-2 text-sm font-medium text-secondary-700 dark:text-secondary-300 pt-2 border-t border-secondary-200 dark:border-secondary-600">
					<Clock className="h-4 w-4" />
					Exclusions (hosts excluded from this policy when applied via group)
				</div>
				{exclusions.length === 0 ? (
					<p className="text-sm text-secondary-500">No exclusions.</p>
				) : (
					<ul className="flex flex-wrap gap-2">
						{exclusions.map((exc) => (
							<li
								key={exc.id}
								className="inline-flex items-center gap-1 px-2 py-1 rounded bg-amber-100 dark:bg-amber-900/30 text-sm"
							>
								{exc.hosts?.friendly_name || exc.hosts?.hostname || exc.host_id}
							</li>
						))}
					</ul>
				)}
			</div>
		</div>
	);
}

export default Patching;
