import { useQuery } from "@tanstack/react-query";
import { ArrowLeft, EyeOff, RefreshCw, RotateCcw } from "lucide-react";
import { Link, useParams } from "react-router-dom";
import ErrorPanel from "../../../components/ErrorPanel";
import PageHeader, {
	HeaderIconButton,
} from "../../../components/layout/PageHeader";
import {
	PackageListDisplay,
	PackageNameList,
} from "../../../components/PackageListDisplay";
import { PatchRunStatusBadge } from "../../../components/PatchRunStatusBadge";
import RunItemsCard from "../../../components/patching/RunItemsCard";
import { useAuth } from "../../../contexts/AuthContext";
import { usePageRefresh } from "../../../hooks/usePageRefresh";
import { formatDate } from "../../../utils/api";
import { patchingAPI } from "../../../utils/patchingApi";
import { formatPlannedTime } from "../../../utils/plannedTime";
import { runHostName, runOutcome } from "../../../utils/runOutcome";
import { LoadingBlock } from "../vulnParts";
import ClientRunActions from "./ClientRunActions";
import { useClientActions } from "./clientActions";
import { DECLINED_BY_PROVIDER, isDeclinedByProvider } from "./clientRuns";

const REFRESH_MS = {
	queued: 5000,
	pending_validation: 5000,
	running: 5000,
	validated: 15000,
	pending_approval: 15000,
	scheduled: 30000,
};

const withoutAgentText = (items) =>
	(items || []).map((item) => ({ ...item, message: "" }));

const Row = ({ label, children }) => (
	<div>
		<dt className="text-xs font-medium text-secondary-500 dark:text-white/70">
			{label}
		</dt>
		<dd className="mt-1 break-words text-sm text-secondary-900 dark:text-white">
			{children}
		</dd>
	</div>
);

const ClientRunDetail = () => {
	const { id } = useParams();
	const { user } = useAuth();
	const { canPatch } = useClientActions();
	const queryKey = ["patching-run", id];
	const {
		data: run,
		isLoading,
		error,
		refetch,
	} = useQuery({
		queryKey,
		queryFn: () => patchingAPI.getRunById(id),
		refetchInterval: (query) => REFRESH_MS[query.state.data?.status] ?? false,
	});
	const { refresh, isRefreshing } = usePageRefresh([queryKey]);

	const back = (
		<Link
			to="/patching"
			aria-label="Back to Patching"
			className="inline-flex min-h-[44px] min-w-[44px] self-start flex-shrink-0 items-center justify-center text-secondary-500 hover:text-secondary-700 dark:text-white dark:hover:text-secondary-200 md:min-h-0 md:min-w-0"
		>
			<ArrowLeft className="h-5 w-5" />
		</Link>
	);

	if (isLoading) return <LoadingBlock />;

	if (!run || [403, 404].includes(error?.response?.status)) {
		return (
			<div className="flex flex-col gap-4">
				{back}
				{error && error.response?.status !== 404 ? (
					<ErrorPanel
						title="Could not load this patch run"
						error={error}
						onRetry={refetch}
					/>
				) : (
					<div className="card p-8 text-center text-secondary-600 dark:text-secondary-300">
						This patch run could not be found.
					</div>
				)}
			</div>
		);
	}

	const hostName = runHostName(run);
	const packages = run.packages_affected ?? [];

	return (
		<div className="flex flex-col gap-6">
			<PageHeader
				title={`Run on ${hostName}`}
				actions={
					<HeaderIconButton
						icon={RefreshCw}
						label="Refresh this run"
						onClick={() => refresh()}
						disabled={isRefreshing}
						spinning={isRefreshing}
					/>
				}
			/>

			<div className="flex min-w-0 items-start gap-3">
				{back}
				<div className="min-w-0">
					<h1 className="truncate text-lg font-semibold text-secondary-900 dark:text-white">
						Run on {hostName}
					</h1>
					<div className="mt-1 flex flex-wrap items-center gap-2 text-sm text-secondary-600 dark:text-white/80">
						<PatchRunStatusBadge run={run} />
						<span>
							{canPatch && isDeclinedByProvider(run)
								? DECLINED_BY_PROVIDER
								: runOutcome(run, user)?.headline}
						</span>
					</div>
				</div>
			</div>

			{canPatch && <ClientRunActions key={run.id} run={run} />}

			{run.reboot_required === true && (
				<p className="flex items-start gap-3 rounded-lg border border-warning-200 bg-warning-50 p-4 text-sm font-medium text-warning-800 dark:border-warning-600 dark:bg-warning-900/30 dark:text-warning-200">
					<RotateCcw className="h-5 w-5 flex-shrink-0" aria-hidden="true" />
					This host needs a reboot to finish installing updates.
				</p>
			)}

			<div className="grid grid-cols-1 gap-6 lg:grid-cols-3">
				<section className="card p-4 sm:p-6 lg:self-start">
					<h2 className="mb-4 text-lg font-medium text-secondary-900 dark:text-white">
						Run summary
					</h2>
					<dl className="flex flex-col gap-4">
						<Row label="Host">
							<Link
								to={`/hosts/${run.host_id}`}
								className="text-primary-600 hover:underline dark:text-primary-400"
							>
								{hostName}
							</Link>
						</Row>
						<Row label="Requested">
							<PackageListDisplay run={{ ...run, packages_affected: null }} />
						</Row>
						{run.scheduled_at &&
							["queued", "scheduled"].includes(run.status) && (
								<Row label="Scheduled for">
									{formatPlannedTime(run.scheduled_at)}
								</Row>
							)}
						<Row label="Started">
							{formatDate(run.started_at || run.created_at)}
						</Row>
						<Row label="Completed">
							{run.completed_at ? formatDate(run.completed_at) : "-"}
						</Row>
					</dl>
				</section>

				<div className="flex min-w-0 flex-col gap-6 lg:col-span-2">
					<section className="card p-4 sm:p-6">
						<h2 className="mb-4 text-lg font-medium text-secondary-900 dark:text-white">
							Packages{packages.length > 0 && ` (${packages.length})`}
						</h2>
						{packages.length > 0 ? (
							<div className="max-h-80 overflow-auto text-sm text-secondary-700 dark:text-secondary-300">
								<PackageNameList
									packages={packages}
									packageIds={run.package_ids}
									showIcon={false}
								/>
							</div>
						) : (
							<p className="text-sm text-secondary-500 dark:text-secondary-300">
								No packages are recorded for this run.
							</p>
						)}
					</section>

					<RunItemsCard items={withoutAgentText(run.items)} />

					<p className="card flex items-center gap-3 p-4 text-sm text-secondary-600 dark:text-secondary-300 sm:p-6">
						<EyeOff className="h-5 w-5 flex-shrink-0" aria-hidden="true" />
						Output is not shown to client accounts.
					</p>
				</div>
			</div>
		</div>
	);
};

export default ClientRunDetail;
