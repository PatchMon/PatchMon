import { useQuery } from "@tanstack/react-query";
import { ChevronDown, Info } from "lucide-react";
import { useState } from "react";
import { useHasMacHosts, useHasWindowsHosts } from "../../hooks/useHasMacHosts";
import { complianceAPI } from "../../utils/complianceApi";
import TableShell from "../ui/TableShell";

const SUPPORTED_PROFILES = [
	{ os: "Ubuntu", profiles: "CIS Level 1 Server, CIS Level 2 Server" },
	{ os: "Debian", profiles: "CIS Level 1 Server, CIS Level 2 Server" },
	{ os: "RHEL", profiles: "CIS Level 1 Server, CIS Level 2 Server" },
	{ os: "CentOS", profiles: "CIS Level 1 Server, CIS Level 2 Server" },
	{ os: "Rocky Linux", profiles: "CIS Level 1 Server, CIS Level 2 Server" },
	{ os: "AlmaLinux", profiles: "CIS Level 1 Server, CIS Level 2 Server" },
	{ os: "Fedora", profiles: "CIS Level 1 Server, CIS Level 2 Server" },
	{ os: "SLES", profiles: "CIS Level 1 Server, CIS Level 2 Server" },
	{ os: "OpenSUSE", profiles: "CIS Level 1 Server, CIS Level 2 Server" },
];

export const serverContentQuery = {
	queryKey: ["server-ssg-info"],
	queryFn: () => complianceAPI.getSSGInfo(),
	staleTime: 30 * 60 * 1000,
};

const OpenScapContentCard = () => {
	const hasMacHosts = useHasMacHosts();
	const hasWindowsHosts = useHasWindowsHosts();
	const [showProfiles, setShowProfiles] = useState(false);
	const { data: serverSSGInfo } = useQuery(serverContentQuery);
	const ssgFileCount = serverSSGInfo?.files?.length ?? 0;

	return (
		<div className="card p-4 md:p-5">
			<div className="flex items-center justify-between">
				<div className="flex items-center gap-2">
					<Info className="h-4 w-4 text-primary-600 dark:text-primary-400" />
					<h3 className="text-sm font-semibold text-secondary-900 dark:text-white">
						OpenSCAP Content
					</h3>
					{(serverSSGInfo?.version || ssgFileCount > 0) && (
						<span className="text-xs text-secondary-400 dark:text-secondary-500">
							{serverSSGInfo.version
								? `Bundled on server: SSG ${serverSSGInfo.version}`
								: "Bundled on server: SSG version unknown"}
							{ssgFileCount > 0 &&
								` · ${ssgFileCount} file${ssgFileCount !== 1 ? "s" : ""}`}
						</span>
					)}
				</div>
				<button
					type="button"
					onClick={() => setShowProfiles(!showProfiles)}
					className="flex items-center gap-1 text-xs text-primary-600 dark:text-primary-400 hover:text-primary-700 dark:hover:text-primary-300"
				>
					{showProfiles ? "Hide details" : "Supported configurations"}
					<ChevronDown
						className={`h-3.5 w-3.5 transition-transform ${showProfiles ? "rotate-180" : ""}`}
					/>
				</button>
			</div>

			{hasWindowsHosts && (
				<p className="text-xs text-secondary-500 dark:text-secondary-400 mt-2">
					Windows Servers are checked against Microsoft's Azure security
					baseline instead of OpenSCAP. The rules are part of the Windows agent,
					so nothing is downloaded from this server.
				</p>
			)}
			{hasMacHosts && (
				<p className="text-xs text-secondary-500 dark:text-secondary-400 mt-2">
					macOS hosts use NIST mSCP instead of OpenSCAP. The mSCP content is
					bundled in the macOS agent, so nothing is downloaded from this server;
					each Mac shows its mSCP content version on its Compliance tab.
				</p>
			)}

			{serverSSGInfo !== undefined && ssgFileCount === 0 && (
				<p className="text-sm text-secondary-500 dark:text-secondary-400 mt-2">
					No SSG content configured on server
				</p>
			)}

			{/* Content the server cannot name is content it will not hand out: the
				    agent endpoint refuses it, so hosts stay on old rules. Staying quiet
				    here would repeat the failure this panel just stopped having. */}
			{ssgFileCount > 0 && !serverSSGInfo.version && (
				<div className="mt-2 p-3 bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md">
					<p className="text-sm text-danger-700 dark:text-danger-300">
						SSG content is present but its release could not be determined, so
						hosts cannot be updated from it. Add a .ssg-version file to the
						content directory containing the release number, for example 0.1.81.
					</p>
				</div>
			)}

			{showProfiles && (
				<div className="mt-3 border-t border-secondary-200 dark:border-secondary-700 pt-3">
					{/* Content files */}
					{serverSSGInfo?.files?.length > 0 && (
						<div className="mb-3">
							<h4 className="text-xs font-medium text-secondary-500 dark:text-secondary-400 uppercase tracking-wider mb-2">
								Content Files
							</h4>
							<div className="flex flex-wrap gap-1.5">
								{serverSSGInfo.files.map((f) => (
									<span
										key={f}
										className="text-xs px-2 py-1 rounded bg-secondary-100 dark:bg-secondary-700 text-secondary-600 dark:text-secondary-300 font-mono"
									>
										{f}
									</span>
								))}
							</div>
						</div>
					)}

					{/* Supported OS + Profiles */}
					<h4 className="text-xs font-medium text-secondary-500 dark:text-secondary-400 uppercase tracking-wider mb-2">
						Supported OS & Profiles
					</h4>
					<TableShell>
						<table className="min-w-full text-xs">
							<thead>
								<tr className="border-b border-secondary-200 dark:border-secondary-700">
									<th className="text-left py-1.5 pr-4 font-medium text-secondary-500 dark:text-white">
										Operating System
									</th>
									<th className="text-left py-1.5 font-medium text-secondary-500 dark:text-white">
										Profiles
									</th>
								</tr>
							</thead>
							<tbody className="divide-y divide-secondary-100 dark:divide-secondary-700">
								{SUPPORTED_PROFILES.map((row) => (
									<tr key={row.os}>
										<td className="py-1.5 pr-4 text-secondary-900 dark:text-white font-medium">
											{row.os}
										</td>
										<td className="py-1.5 text-secondary-500 dark:text-secondary-300">
											{row.profiles}
										</td>
									</tr>
								))}
							</tbody>
						</table>
					</TableShell>
				</div>
			)}
		</div>
	);
};

export default OpenScapContentCard;
