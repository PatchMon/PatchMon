import { useQuery } from "@tanstack/react-query";
import { Info } from "lucide-react";
import { SiAppstore } from "react-icons/si";
import { packagesAPI } from "../../utils/api";
import { isMacOSHost } from "../../utils/hostPlatform";
import {
	isMasSkipReason,
	parseSkippedFromOutput,
	safeHomepage,
} from "./macosAgent";

const TITLES = {
	completed: "Completed with skipped items",
	validated: "Validated with skipped items",
	dry_run_completed: "Validated with skipped items",
};

const MacSkippedNotice = ({ run }) => {
	const title = TITLES[run?.status];
	const applies =
		!!title && isMacOSHost(run?.hosts) && !run?.error_message?.trim?.();
	const skipped = applies ? parseSkippedFromOutput(run.shell_output) : [];
	const needsLinks = skipped.some((item) => isMasSkipReason(item.reason));

	const { data: appStoreRows } = useQuery({
		queryKey: ["packages", "app-store-homepages", run?.host_id],
		queryFn: () =>
			packagesAPI
				.getAll({ host: run.host_id, category: "app-store", limit: 500 })
				.then((res) => res.data?.packages || []),
		enabled: needsLinks && !!run?.host_id,
		staleTime: 5 * 60 * 1000,
	});

	if (skipped.length === 0) return null;

	const homepageFor = (name) => {
		const row = (appStoreRows || []).find((p) => p.name === name);
		if (!row) return null;
		const hostRow = row.packageHosts?.find((h) => h.hostId === run.host_id);
		return safeHomepage(hostRow?.homepage ?? row.homepage);
	};

	return (
		<div
			role="status"
			className="rounded-lg bg-secondary-50 dark:bg-secondary-700/40 border border-secondary-200 dark:border-secondary-600 p-4 flex items-start gap-3"
		>
			<Info className="h-5 w-5 text-secondary-500 dark:text-secondary-300 mt-0.5 flex-shrink-0" />
			<div className="min-w-0 flex-1">
				<p className="text-sm font-medium text-secondary-800 dark:text-secondary-100">
					{title}
				</p>
				<ul className="mt-2 space-y-2">
					{skipped.map((item) => {
						const link = isMasSkipReason(item.reason)
							? homepageFor(item.name)
							: null;
						return (
							<li
								key={item.name}
								className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-secondary-600 dark:text-secondary-300"
							>
								<span className="font-medium text-secondary-800 dark:text-secondary-100 [overflow-wrap:anywhere]">
									{item.name}
								</span>
								<span className="[overflow-wrap:anywhere]">{item.reason}</span>
								{link && (
									<a
										href={link}
										target="_blank"
										rel="noopener noreferrer"
										aria-label={`View ${item.name} in the App Store`}
										className="inline-flex items-center gap-1 min-h-[44px] md:min-h-0 text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline"
									>
										<SiAppstore className="h-3.5 w-3.5" />
										View in App Store
									</a>
								)}
							</li>
						);
					})}
				</ul>
			</div>
		</div>
	);
};

export default MacSkippedNotice;
