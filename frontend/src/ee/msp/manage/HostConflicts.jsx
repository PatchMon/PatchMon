import { AlertTriangle } from "lucide-react";
import { Link } from "react-router-dom";

const HostConflicts = ({ conflicts }) => {
	if (!conflicts?.length) return null;
	return (
		<section
			aria-labelledby="msp-conflicts-title"
			className="rounded-md border border-warning-200 bg-warning-50 p-4 text-sm text-warning-800 dark:border-warning-700 dark:bg-warning-900/30 dark:text-warning-200"
		>
			<div className="flex items-start gap-3">
				<AlertTriangle className="h-5 w-5 flex-shrink-0" aria-hidden="true" />
				<div className="min-w-0 flex-1">
					<h2 id="msp-conflicts-title" className="font-medium">
						{conflicts.length === 1
							? "1 host is in groups of more than one client"
							: `${conflicts.length} hosts are in groups of more than one client`}
					</h2>
					<p className="mt-1">
						None of those clients can see it. To fix this, leave the host in the
						groups of one client only.
					</p>
					<ul className="mt-2 max-h-48 space-y-1 overflow-auto">
						{conflicts.map((host) => (
							<li key={host.host_id}>
								<Link
									to={`/hosts/${host.host_id}`}
									className="font-medium underline"
								>
									{host.friendly_name}
								</Link>
								: {host.clients.join(", ")}
							</li>
						))}
					</ul>
				</div>
			</div>
		</section>
	);
};

export default HostConflicts;
