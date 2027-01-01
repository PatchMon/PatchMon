import { useQueries, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link } from "react-router-dom";
import LoadingBlock from "../../components/ui/LoadingBlock";
import TableShell from "../../components/ui/TableShell";
import { patchingAPI } from "../../utils/patchingApi";
import { formatPlannedTime } from "../../utils/plannedTime";
import { LimitTip } from "./limitTips";
import { EarlierText, ErrorPanel, KevBadge, SeverityBadge } from "./shared";
import { vulnAPI, vulnKeys } from "./vulnApi";
import { atLeast, formatCvss, LOWER_LIMIT_TEXT } from "./vulnUtils";

const FIRST = 5;
const MORE_HOSTS = 20;
const MAX_IDS = 100;
const WINDOW_HOSTS = 10;
const TH =
	"px-2 py-1.5 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap";
const TD = "px-2 py-1.5 text-sm text-secondary-900 dark:text-white";

export const PanelTitle = ({ children }) => (
	<h3 className="text-sm font-medium text-secondary-900 dark:text-white mb-2">
		{children}
	</h3>
);

const PanelTable = ({ label, heads, children }) => (
	<TableShell unbounded>
		<table aria-label={label} className="w-full">
			<thead className="bg-secondary-50 dark:bg-secondary-700">
				<tr>
					{heads.map((h) => (
						<th key={h} scope="col" className={TH}>
							{h}
						</th>
					))}
				</tr>
			</thead>
			<tbody className="divide-y divide-secondary-200 dark:divide-secondary-600">
				{children}
			</tbody>
		</table>
	</TableShell>
);

const MoreButton = ({ onClick, children }) => (
	<button
		type="button"
		onClick={onClick}
		className="mt-2 text-sm text-primary-600 dark:text-primary-400 hover:underline min-h-[44px] sm:min-h-0"
	>
		{children}
	</button>
);

const count = (n) => n.toLocaleString("en-GB");

export const PanelCves = ({ title, query, total, onOpenCve, onViewAll }) => {
	const [all, setAll] = useState(false);
	const params = {
		...query,
		ids: query.ids?.slice(0, MAX_IDS).join(","),
		page_size: MAX_IDS,
	};
	const { data, isLoading, error, refetch } = useQuery({
		queryKey: vulnKeys.cves(params),
		queryFn: () => vulnAPI.getCves(params),
	});
	const items = data?.items ?? [];
	const n = total ?? data?.total ?? 0;
	const shown = all ? items : items.slice(0, FIRST);
	const more = Boolean(data?.counts_incomplete);

	return (
		<section>
			<PanelTitle>
				{title} ({atLeast(n, more)})
				<LimitTip text={more ? LOWER_LIMIT_TEXT : null} />
			</PanelTitle>
			{isLoading ? (
				<LoadingBlock className="h-24" />
			) : error && !data ? (
				<ErrorPanel
					error={error}
					onRetry={refetch}
					title="Could not load the CVEs"
				/>
			) : (
				<>
					<PanelTable
						label={title}
						heads={["CVE", "Severity", "CVSS", "Exploit"]}
					>
						{shown.map((c) => (
							<tr key={c.id}>
								<td className={`${TD} whitespace-nowrap`}>
									<button
										type="button"
										onClick={() => onOpenCve(c.id)}
										className="font-mono text-primary-700 dark:text-primary-300 hover:underline min-h-[44px] sm:min-h-0"
									>
										{c.id}
									</button>
								</td>
								<td className={TD}>
									<SeverityBadge severity={c.severity} />
								</td>
								<td className={`${TD} tabular-nums`}>{formatCvss(c.cvss)}</td>
								<td className={TD}>
									{c.kev ? <KevBadge kev /> : c.has_exploit ? "Public" : "-"}
								</td>
							</tr>
						))}
					</PanelTable>
					{!all && items.length > FIRST && (
						<MoreButton onClick={() => setAll(true)}>
							Show {count(items.length - FIRST)} more
						</MoreButton>
					)}
					{(all || items.length <= FIRST) &&
						n > items.length &&
						(onViewAll ? (
							<MoreButton onClick={onViewAll}>
								See all {atLeast(n, more)} in CVEs
							</MoreButton>
						) : (
							<p className="mt-2 text-sm text-secondary-500 dark:text-white/70">
								And {atLeast(n - items.length, more)} more.
							</p>
						))}
				</>
			)}
		</section>
	);
};

export const windowText = (preview) => {
	if (!preview) return "-";
	if (preview.patch_delay_type === "immediate" || !preview.run_at_iso)
		return "None planned";
	return formatPlannedTime(preview.run_at_iso);
};

const installedText = (list) => {
	const versions = [...new Set(list.map((i) => i.installed_version))].filter(
		Boolean,
	);
	if (versions.length === 0) return "-";
	return versions.length === 1
		? versions[0]
		: `${versions[0]} +${versions.length - 1}`;
};

export const PanelHosts = ({ hosts, installs, showWindow }) => {
	const [limit, setLimit] = useState(FIRST);
	const shown = hosts.slice(0, limit);
	const previews = useQueries({
		queries: shown.slice(0, showWindow ? WINDOW_HOSTS : 0).map((h) => ({
			queryKey: ["patching-preview-run", h.id],
			queryFn: () => patchingAPI.getPreviewRun(h.id),
			staleTime: 60 * 1000,
			retry: false,
		})),
	});
	const left = hosts.length - shown.length;

	return (
		<section>
			<PanelTitle>Hosts ({count(hosts.length)})</PanelTitle>
			<PanelTable
				label="Hosts"
				heads={[
					"Host",
					...(installs ? ["Installed"] : []),
					...(showWindow ? ["Next patch window"] : []),
				]}
			>
				{shown.map((h, i) => (
					<tr key={h.id}>
						<td className={`${TD} [overflow-wrap:anywhere]`}>
							<Link
								to={`/hosts/${h.id}?tab=vulnerabilities`}
								className="inline-flex items-center text-primary-700 dark:text-primary-300 hover:underline min-h-[44px] sm:min-h-0"
							>
								{h.hostname || h.id}
							</Link>
							<EarlierText row={h} />
						</td>
						{installs && (
							<td
								className={`${TD} font-mono text-xs [overflow-wrap:anywhere]`}
							>
								{installedText(installs.filter((x) => x.host_id === h.id))}
							</td>
						)}
						{showWindow && (
							<td className={TD}>{windowText(previews[i]?.data)}</td>
						)}
					</tr>
				))}
			</PanelTable>
			{left > 0 && (
				<MoreButton onClick={() => setLimit((n) => n + MORE_HOSTS)}>
					Show {count(Math.min(MORE_HOSTS, left))} more
					{left > MORE_HOSTS ? ` of ${count(left)}` : ""}
				</MoreButton>
			)}
		</section>
	);
};

export const useInstalls = (name) =>
	useQuery({
		queryKey: vulnKeys.installs([name]),
		queryFn: () => vulnAPI.getInstalls([name]),
		enabled: Boolean(name),
	});
