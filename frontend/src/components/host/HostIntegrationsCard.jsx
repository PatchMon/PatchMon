import { failedToLoad } from "../../utils/loadErrors";
import LoadError from "../LoadError";
import OverviewCard from "./OverviewCard";

const Row = ({ label, on, detail }) => (
	<li className="flex items-center justify-between gap-3 py-2.5">
		<span className="min-w-0">
			<span className="block text-sm font-medium text-secondary-900 dark:text-white">
				{label}
			</span>
			{detail && (
				<span className="block text-xs text-secondary-600 dark:text-secondary-300">
					{detail}
				</span>
			)}
		</span>
		<span className={on ? "badge-success" : "badge-secondary"}>
			{on ? "On" : "Off"}
		</span>
	</li>
);

export const scanModeText = (mode) =>
	mode === "on-demand" ? "On demand only" : "Scheduled scans";

const HostIntegrationsCard = ({ query, onOpenPolicy }) => {
	const data = query.data?.data;
	const docker = Boolean(data?.integrations?.docker);
	const compliance = Boolean(data?.integrations?.compliance);
	return (
		<OverviewCard
			title="Enabled integrations"
			link={{ onClick: onOpenPolicy, label: "See the host's policy" }}
		>
			<LoadError query={query} what="the integrations" compact />
			{!failedToLoad(query) && data && (
				<ul className="divide-y divide-secondary-200 dark:divide-secondary-700">
					<Row label="Docker" on={docker} />
					<Row
						label="Compliance"
						on={compliance}
						detail={compliance ? scanModeText(data.compliance_mode) : null}
					/>
					{compliance && (
						<>
							<Row
								label="OpenSCAP"
								on={Boolean(data.compliance_openscap_enabled)}
							/>
							<Row
								label="Docker Bench"
								on={Boolean(data.compliance_docker_bench_enabled)}
							/>
						</>
					)}
				</ul>
			)}
		</OverviewCard>
	);
};

export default HostIntegrationsCard;
