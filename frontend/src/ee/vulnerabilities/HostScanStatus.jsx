import { RefreshCw } from "lucide-react";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useInWorkspace } from "../msp/workspaces/useInWorkspace";
import { useWorkspacesOn } from "../msp/workspaces/useWorkspacesOn";
import { useScanWatch, WATCH_STOPPED_TEXT } from "./useVulnScan";
import { lastScanSummary, scanBlockText } from "./vulnApi";
import { noCoverageText, scanProblemText, unsupportedText } from "./vulnUtils";

const statusText = (data, { on, stoppedText, workspacesOn, provider }) => {
	const block = data.scan_block;
	if (block?.reason === "unsupported_os")
		return `${unsupportedText(data.os)} Turning it on has no effect on this host.`;
	if (!on) return null;
	if (data.scan_progress)
		return [
			data.scan_progress === "requested"
				? "The agent was asked to scan. The scan starts by itself."
				: "A scan is running.",
			stoppedText,
		]
			.filter(Boolean)
			.join(" ");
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
		stoppedText,
	]
		.filter(Boolean)
		.join(" ");
};

const HostScanStatus = ({ hostId, on }) => {
	const { hasModule } = useAuth();
	const workspacesOn = useWorkspacesOn();
	const provider = useInWorkspace();
	const {
		state: data,
		stopped,
		resume,
	} = useScanWatch(hostId, { enabled: hasModule("pmvas") });
	if (!data) return null;
	const text = statusText(data, {
		on,
		stoppedText: stopped ? WATCH_STOPPED_TEXT : null,
		workspacesOn,
		provider,
	});
	if (!text) return null;
	return (
		<p
			role="status"
			className="mt-1 text-xs text-secondary-600 dark:text-secondary-200"
		>
			{on && data.scan_progress && !stopped && (
				<RefreshCw className="mr-1 inline h-3 w-3 animate-spin" />
			)}
			{text}
			{on && stopped && (
				<>
					{" "}
					<button
						type="button"
						onClick={resume}
						className="underline font-medium"
					>
						Refresh
					</button>
				</>
			)}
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
