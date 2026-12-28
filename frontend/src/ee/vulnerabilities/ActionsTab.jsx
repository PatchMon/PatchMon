import { CheckCircle, ScanSearch, Search } from "lucide-react";
import { useMemo, useState } from "react";
import { useGlassSegmented } from "../../components/glass/useGlassSegmented";
import LoadingBlock from "../../components/ui/LoadingBlock";
import Toggle from "../../components/ui/Toggle";
import ActionCard from "./ActionCard";
import {
	Chip,
	EmptyState,
	ErrorPanel,
	SearchBox,
	useUrlSearch,
} from "./shared";
import { useNothingChecked, useVulnCoverage } from "./useVulnCoverage";
import {
	ACTION_KIND_LABELS,
	ACTION_KINDS,
	canPatchAction,
	countByKind,
	planImpact,
	sortActions,
} from "./vulnUtils";

const PAGE = 20;

const ActionsTab = ({
	actions,
	isLoading,
	error,
	refetch,
	canManage,
	onPatch,
	onViewCve,
	kind,
	onKind,
}) => {
	const [search, setSearch, urlSearch] = useUrlSearch("q");
	const [patchableOnly, setPatchableOnly] = useState(false);
	const [limit, setLimit] = useState(PAGE);
	const q = urlSearch.toLowerCase();
	const seg = useGlassSegmented([kind]);
	const coverage = useVulnCoverage();
	const nothingChecked = useNothingChecked();

	const counts = useMemo(() => countByKind(actions), [actions]);
	const kinds = ACTION_KINDS.filter((k) => counts[k]);
	const sorted = useMemo(() => sortActions(actions), [actions]);
	const filtered = useMemo(
		() =>
			sorted.filter((a) => {
				if (kind && kind !== "all" && a.kind !== kind) return false;
				if (patchableOnly && !canPatchAction(a)) return false;
				if (!q) return true;
				const hay = [
					a.title,
					a.why,
					...(a.packages || []).map((p) =>
						typeof p === "string" ? p : p?.name,
					),
					...(a.hosts || []).map((h) => h?.hostname),
					...(a.cves || []).map((c) => (typeof c === "string" ? c : c?.id)),
				]
					.filter(Boolean)
					.join(" ")
					.toLowerCase();
				return hay.includes(q);
			}),
		[sorted, kind, patchableOnly, q],
	);
	const impact = planImpact(filtered);

	if (isLoading) return <LoadingBlock />;
	if (error && !actions) return <ErrorPanel error={error} onRetry={refetch} />;

	if (!actions?.length) {
		return (
			<div className="card">
				<EmptyState
					icon={nothingChecked ? ScanSearch : CheckCircle}
					title={nothingChecked ? "Not checked yet" : "No actions needed"}
					note={coverage}
				>
					{nothingChecked
						? null
						: "Every scanned host is clear of known vulnerabilities and exposure findings. New CVEs are matched on every scan."}
				</EmptyState>
			</div>
		);
	}

	return (
		<div className="flex flex-col gap-4">
			<div className="card p-4 sm:p-6 flex flex-col gap-4">
				<div className="flex flex-col sm:flex-row gap-3 sm:items-center">
					<SearchBox
						value={search}
						onChange={setSearch}
						placeholder="Search actions, hosts, packages or CVEs"
					/>
					<Toggle
						checked={patchableOnly}
						onChange={setPatchableOnly}
						label="Patchable only"
						size="sm"
					/>
				</div>
				<div
					ref={seg.ref}
					className="flex flex-wrap gap-2 glass-segmented"
					data-tone="soft"
				>
					{seg.indicator}
					<Chip
						active={!kind || kind === "all"}
						onClick={() => onKind("all")}
						count={actions.length}
					>
						All
					</Chip>
					{kinds.map((k) => (
						<Chip
							key={k}
							active={kind === k}
							onClick={() => onKind(k)}
							count={counts[k]}
						>
							{ACTION_KIND_LABELS[k]}
						</Chip>
					))}
				</div>
				<p className="text-sm text-secondary-600 dark:text-white/80">
					Work top to bottom. The plan is ranked by known exploitation, then
					severity and reach.{" "}
					{filtered.length > 0 && (
						<>
							Doing all {filtered.length} resolves up to{" "}
							<strong className="text-secondary-900 dark:text-white">
								{impact.cves.toLocaleString("en-GB")} CVEs
							</strong>
							{impact.kernel > 0
								? ` (${impact.kernel.toLocaleString("en-GB")} through the kernel upgrade)`
								: ""}
							{impact.kev > 0 && (
								<>
									{" "}
									(
									<strong className="text-danger-700 dark:text-danger-300">
										{impact.kev} known exploited
									</strong>
									)
								</>
							)}{" "}
							on {impact.hosts} {impact.hosts === 1 ? "host" : "hosts"}.
						</>
					)}
				</p>
			</div>

			<div className="card p-4 sm:p-6">
				{filtered.length === 0 ? (
					<EmptyState icon={Search} title="No actions match your filters">
						Try another kind or clear the search.
					</EmptyState>
				) : (
					<ol className="divide-y divide-secondary-200 dark:divide-secondary-600">
						{filtered.slice(0, limit).map((a, i) => (
							<ActionCard
								key={a.id || `${a.kind}-${i}`}
								action={a}
								rank={i + 1}
								canManage={canManage}
								onPatch={onPatch}
								onViewCves={onViewCve}
							/>
						))}
					</ol>
				)}
				{filtered.length > limit && (
					<div className="mt-4 flex justify-center">
						<button
							type="button"
							onClick={() => setLimit((n) => n + PAGE)}
							className="btn-outline min-h-[44px] sm:min-h-[36px]"
						>
							Show {Math.min(PAGE, filtered.length - limit)} more of{" "}
							{filtered.length - limit} remaining
						</button>
					</div>
				)}
			</div>
		</div>
	);
};

export default ActionsTab;
