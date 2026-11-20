import { ScanSearch, Server } from "lucide-react";
import { Link } from "react-router-dom";
import { EmptyState } from "./shared";

export const vulnSetupNeeded = (totals = {}) => {
	const noHosts = (totals.hosts_total ?? 0) === 0;
	const neverScanned = !noHosts && (totals.hosts_scanned ?? 0) === 0;
	return { noHosts, neverScanned, blocked: noHosts || neverScanned };
};

const VulnSetupState = ({ totals = {}, canScan, readOnly, scan }) => {
	const { noHosts } = vulnSetupNeeded(totals);
	if (noHosts) {
		return (
			<div className="card">
				<EmptyState
					icon={Server}
					title="Enrol a host to start"
					action={
						<Link
							to="/hosts"
							className="btn-primary inline-flex items-center gap-2 min-h-[44px]"
						>
							<Server className="h-4 w-4" />
							Go to Hosts
						</Link>
					}
				>
					Vulnerability scanning runs on hosts with the PatchMon agent. Add a
					host, then its packages, ports and users are checked here
					automatically.
				</EmptyState>
			</div>
		);
	}
	return (
		<div className="card">
			<EmptyState
				icon={ScanSearch}
				title="Run your first vulnerability scan"
				action={
					canScan ? (
						<button
							type="button"
							onClick={() => scan.run({ all: true })}
							disabled={scan.isPending}
							className="btn-primary inline-flex items-center gap-2 min-h-[44px] disabled:opacity-50"
						>
							<ScanSearch className="h-4 w-4" />
							Scan {totals.hosts_total}{" "}
							{totals.hosts_total === 1 ? "host" : "hosts"} now
						</button>
					) : null
				}
			>
				{totals.hosts_total}{" "}
				{totals.hosts_total === 1 ? "host is" : "hosts are"} enrolled but none
				has been scanned yet. Agents collect an inventory once a day
				{canScan
					? ", or start one now."
					: readOnly
						? ". Your licence for vulnerability scanning is read-only, so new scans cannot start."
						: ". Ask an administrator to start a scan now."}
			</EmptyState>
		</div>
	);
};

export default VulnSetupState;
