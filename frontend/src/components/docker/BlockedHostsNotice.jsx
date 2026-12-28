import { useQuery } from "@tanstack/react-query";
import { ShieldAlert } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { findBlockedDockerHosts } from "../../utils/blockedDockerHosts";
import LoadError from "../LoadError";
import GuideLink from "../ui/GuideLink";

const GUIDE =
	"https://patchmon.net/docs/patchmon-operator-guide#docker-monitoring-after-2-2-0";
const NAMED = 5;
const REFRESH_MS = 5 * 60 * 1000;

const BlockedHostsNotice = () => {
	const { canViewHosts } = useAuth();
	const [showAll, setShowAll] = useState(false);
	const query = useQuery({
		queryKey: ["docker", "blocked-hosts"],
		queryFn: findBlockedDockerHosts,
		enabled: canViewHosts(),
		staleTime: REFRESH_MS,
		refetchInterval: REFRESH_MS,
	});
	const hosts = canViewHosts() ? (query.data ?? []) : [];

	if (hosts.length === 0) {
		return (
			<LoadError
				query={query}
				what="the list of hosts that block Docker monitoring"
				compact
			/>
		);
	}

	const one = hosts.length === 1;
	const reportOnly = hosts.filter((host) => host.reportOnly).length;
	const shown = showAll ? hosts : hosts.slice(0, NAMED);
	return (
		<div
			role="status"
			className="flex-shrink-0 rounded-lg border border-warning-300 bg-warning-50 p-3 dark:border-warning-600 dark:bg-warning-900/20 sm:p-4"
		>
			<div className="flex items-start gap-2">
				<ShieldAlert className="mt-0.5 h-5 w-5 flex-shrink-0 text-warning-600 dark:text-warning-400" />
				<div className="min-w-0 flex-1 text-sm text-warning-700 dark:text-warning-300">
					<p className="font-medium text-warning-800 dark:text-warning-200">
						{one
							? "1 host no longer sends Docker data"
							: `${hosts.length} hosts no longer send Docker data`}
					</p>
					<p className="mt-1">
						Since version 2.2 the agent on Linux does not run as root, so{" "}
						{one ? "the host has" : "each host has"} to allow Docker monitoring.
						Until then this page shows{" "}
						{one ? "its last known data." : "their last known data."}
					</p>
					<ul className="mt-1 flex max-h-60 flex-wrap gap-x-4 overflow-y-auto md:gap-y-1">
						{shown.map((host) => (
							<li key={host.id} className="min-w-0">
								<Link
									to={`/hosts/${encodeURIComponent(host.id)}?tab=policy`}
									className="inline-flex min-h-[44px] items-center font-medium underline [overflow-wrap:anywhere] md:min-h-0"
								>
									{host.name}
								</Link>
							</li>
						))}
						{hosts.length > NAMED && (
							<li>
								<button
									type="button"
									aria-expanded={showAll}
									onClick={() => setShowAll((all) => !all)}
									className="inline-flex min-h-[44px] items-center font-medium underline md:min-h-0"
								>
									{showAll ? "Show fewer" : `Show all ${hosts.length}`}
								</button>
							</li>
						)}
					</ul>
					<p className="mt-1">
						The fix is one line in{" "}
						<code className="font-mono text-xs">/etc/patchmon/policy.yaml</code>{" "}
						on {one ? "the host" : "each host"}:{" "}
						<code className="font-mono text-xs">allow_docker_socket: true</code>
						{reportOnly > 0 && (
							<>
								{". "}
								{one
									? "This host is also in"
									: `${reportOnly} of these hosts ${reportOnly === 1 ? "is" : "are"} also in`}{" "}
								<code className="font-mono text-xs">report-only</code> mode,
								which blocks Docker as well
							</>
						)}
						.
					</p>
					<GuideLink href={GUIDE}>How to allow Docker monitoring</GuideLink>
				</div>
			</div>
		</div>
	);
};

export default BlockedHostsNotice;
