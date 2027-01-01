import { useQuery } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useInWorkspace } from "../msp/workspaces/useInWorkspace";
import { useWorkspacesOn } from "../msp/workspaces/useWorkspacesOn";
import {
	hostRefetchMs,
	lastScanSummary,
	scanBlockText,
	vulnAPI,
	vulnKeys,
} from "./vulnApi";
import { noCoverageText, scanProblemText, unsupportedText } from "./vulnUtils";

const statusText = (data, { on, workspacesOn, provider }) => {
	const block = data.scan_block;
	if (block?.reason === "unsupported_os")
		return `${unsupportedText(data.os)} Turning it on has no effect on this host.`;
	if (!on) return null;
	if (data.scan_progress === "requested")
		return "The agent was asked to scan. The scan starts by itself.";
	if (data.scan_progress === "running") return "A scan is running.";
	const last =
		lastScanSummary(data.last_scan) ??
		(data.no_coverage ? noCoverageText(data.os) : null);
	const waits =
		block?.reason === "offline" && !data.last_scan
			? "The agent is offline. The first scan starts by itself when it reconnects."
			: scanBlockText(block, workspacesOn);
	return [
		last,
		scanProblemText(data.last_scan, { os: data.os, provider }),
		waits,
	]
		.filter(Boolean)
		.join(" ");
};

const HostScanStatus = ({ hostId, on }) => {
	const { hasModule } = useAuth();
	const workspacesOn = useWorkspacesOn();
	const provider = useInWorkspace();
	const { data } = useQuery({
		queryKey: vulnKeys.hostScan(hostId),
		queryFn: () => vulnAPI.getHostScan(hostId),
		enabled: Boolean(hostId) && hasModule("pmvas"),
		retry: false,
		refetchInterval: (query) => hostRefetchMs({ host: query.state.data }),
	});
	if (!data) return null;
	const text = statusText(data, { on, workspacesOn, provider });
	if (!text) return null;
	return (
		<p
			role="status"
			className="mt-1 text-xs text-secondary-600 dark:text-secondary-200"
		>
			{on && data.scan_progress && (
				<RefreshCw className="mr-1 inline h-3 w-3 animate-spin" />
			)}
			{text}
			{on && data.last_scan && !data.scan_progress && (
				<>
					{" "}
					<Link
						to={`/hosts/${hostId}?tab=vulnerabilities`}
						className="underline font-medium"
					>
						See the results
					</Link>
				</>
			)}
		</p>
	);
};

export default HostScanStatus;
