import { ScanSearch, Server } from "lucide-react";
import { Link } from "react-router-dom";
import { EmptyState } from "./shared";
import { cveLimitText } from "./vulnUtils";

export const vulnSetupNeeded = (totals = {}, actions = []) => {
	const noHosts = (totals.hosts_total ?? 0) === 0;
	const hasOldFindings = totals.hosts_not_checked > 0 && actions.length > 0;
	const neverScanned =
		!noHosts && (totals.hosts_scanned ?? 0) === 0 && !hasOldFindings;
	return { noHosts, neverScanned, blocked: noHosts || neverScanned };
};

const VulnSetupState = ({ totals = {}, cveLimit, canScan, readOnly, scan }) => {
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
	if (cveLimit) {
		return (
			<div className="card">
				<EmptyState icon={ScanSearch} title="No host is checked yet">
					{cveLimitText(cveLimit)}
				</EmptyState>
			</div>
		);
	}
	if (totals.hosts_not_checked > 0) {
		return (
			<div className="card">
				<EmptyState
					icon={ScanSearch}
					title="No host is checked yet"
					action={
						<Link
							to="/vulnerabilities?tab=scans"
							className="btn-primary inline-flex items-center gap-2 min-h-[44px]"
						>
							<ScanSearch className="h-4 w-4" />
							See the scans
						</Link>
					}
				>
					The CVE service could not check your hosts, so it is not known whether
					they have CVEs. The scans say why.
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
