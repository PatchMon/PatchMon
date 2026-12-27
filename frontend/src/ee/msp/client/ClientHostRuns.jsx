import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { History } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router-dom";
import ErrorPanel from "../../../components/ErrorPanel";
import { CompactPackageSummary } from "../../../components/PackageListDisplay";
import { PatchRunStatusBadge } from "../../../components/PatchRunStatusBadge";
import TableShell from "../../../components/ui/TableShell";
import { formatDate } from "../../../utils/api";
import { patchingAPI } from "../../../utils/patchingApi";
import {
	EmptyState,
	LoadingBlock,
	Pager,
	TABLE_CLASS,
	TBODY_CLASS,
	TD_CLASS,
	TH_CLASS,
	THEAD_CLASS,
} from "../vulnParts";

const PAGE_SIZE = 25;

const RunLink = ({ run }) => (
	<Link
		to={`/patching/runs/${run.id}`}
		className="inline-flex min-h-[44px] items-center text-primary-600 hover:underline dark:text-primary-400 md:min-h-0"
	>
		View
	</Link>
);

const ClientHostRuns = ({ hostId }) => {
	const [page, setPage] = useState(1);
	const { data, isLoading, error, refetch } = useQuery({
		queryKey: ["patching-runs", hostId, "client", page],
		queryFn: () =>
			patchingAPI.getRuns({
				host_id: hostId,
				limit: PAGE_SIZE,
				offset: (page - 1) * PAGE_SIZE,
			}),
		placeholderData: keepPreviousData,
		staleTime: 15 * 1000,
	});

	if (isLoading) return <LoadingBlock />;
	if (error && !data) {
		return (
			<ErrorPanel
				title="Could not load the patch history"
				error={error}
				onRetry={refetch}
			/>
		);
	}

	const runs = data?.runs ?? [];
	if (runs.length === 0) {
		return (
			<div className="card">
				<EmptyState icon={History} title="No patch runs on this host yet" />
			</div>
		);
	}

	return (
		<div className="card flex flex-col gap-4 p-4 sm:p-6">
			<TableShell className="hidden md:block">
				<table className={TABLE_CLASS}>
					<thead className={THEAD_CLASS}>
						<tr>
							<th className={TH_CLASS}>Type</th>
							<th className={TH_CLASS}>Status</th>
							<th className={TH_CLASS}>Started</th>
							<th className={TH_CLASS}>Completed</th>
							<th className={TH_CLASS}>Details</th>
						</tr>
					</thead>
					<tbody className={TBODY_CLASS}>
						{runs.map((run) => (
							<tr key={run.id} className="row-hover">
								<td className={TD_CLASS}>
									<CompactPackageSummary run={run} />
								</td>
								<td className={`${TD_CLASS} whitespace-nowrap`}>
									<PatchRunStatusBadge run={run} />
								</td>
								<td className={`${TD_CLASS} whitespace-nowrap`}>
									{formatDate(run.started_at || run.created_at)}
								</td>
								<td className={`${TD_CLASS} whitespace-nowrap`}>
									{run.completed_at ? formatDate(run.completed_at) : "-"}
								</td>
								<td className={TD_CLASS}>
									<RunLink run={run} />
								</td>
							</tr>
						))}
					</tbody>
				</table>
			</TableShell>
			<ul className="space-y-3 md:hidden" data-glass-table>
				{runs.map((run) => (
					<li key={run.id} className="card space-y-2 p-4">
						<div className="flex items-start justify-between gap-2">
							<CompactPackageSummary run={run} />
							<PatchRunStatusBadge run={run} />
						</div>
						<div className="flex items-center justify-between gap-2 text-xs text-secondary-600 dark:text-secondary-300">
							{formatDate(run.started_at || run.created_at)}
							<RunLink run={run} />
						</div>
					</li>
				))}
			</ul>
			<Pager
				page={page}
				pageSize={PAGE_SIZE}
				total={data?.pagination?.total ?? runs.length}
				onPage={setPage}
			/>
		</div>
	);
};

export default ClientHostRuns;
