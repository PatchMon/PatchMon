import { useQuery } from "@tanstack/react-query";
import { ChevronRight, Lock } from "lucide-react";
import { useAuth } from "../../contexts/AuthContext";
import { vulnAPI, vulnKeys } from "../../ee/vulnerabilities/vulnApi";
import { formatRelativeTime } from "../../utils/api";
import { hostIsFreeBSD, hostIsWindows } from "../../utils/hostPlatform";
import { effectivePolicyQueryKey, hostPolicyAPI } from "../../utils/hostPolicy";
import { failedToLoad } from "../../utils/loadErrors";
import LoadError from "../LoadError";
import HypervisorRow from "./HypervisorRow";
import OverviewCard from "./OverviewCard";

const ON = { label: "On", badge: "badge-success" };
const OFF = { label: "Off", badge: "badge-secondary" };

const joined = (parts) => {
	const [first, ...rest] = parts.filter(Boolean);
	return first
		? [first, ...rest.map((p) => p[0].toLowerCase() + p.slice(1))].join(", ")
		: null;
};

const Detail = ({ text }) =>
	text ? (
		<span className="block text-xs text-secondary-600 dark:text-secondary-300 [overflow-wrap:anywhere]">
			{text}
		</span>
	) : null;

const Row = ({ label, state, details = [] }) => (
	<li className="flex items-center justify-between gap-3 py-2.5">
		<span className="min-w-0">
			<span className="block text-sm font-medium text-secondary-900 dark:text-white">
				{label}
			</span>
			<Detail text={joined(details)} />
		</span>
		{state && (
			<span className={`${state.badge} flex-shrink-0 gap-1 whitespace-nowrap`}>
				{state.locked && <Lock className="h-3 w-3" aria-hidden="true" />}
				{state.label}
			</span>
		)}
	</li>
);

export const scanModeText = (mode) =>
	mode === "on-demand" ? "On demand only" : "Scheduled scans";

const sourceText = (source) => {
	switch (source?.kind) {
		case "host_lock":
			return "Blocked by policy.yaml on the host";
		case "host":
			if (!source.policy_id) return "Set on this host";
			break;
		case "default":
			return source.policy_id ? "From the default policy" : null;
		case "group":
			break;
		default:
			return null;
	}
	if (source.policy_name) return `From policy ${source.policy_name}`;
	return source.policy_id ? "From its policy" : null;
};

// The switch and the policy differ while a change is on its way to the agent.
const sourceWhenApplied = (effective, key, wanted, on) =>
	(wanted ?? null) !== null && wanted === on
		? sourceText(effective.sources?.[key])
		: null;

const lastScanText = (view) => {
	if (!view) return null;
	const { host = {}, last_scan: scan } = view;
	if (host.scanned === false || host.not_checked)
		return host.not_checked ? "Not checked yet" : "Not scanned yet";
	if (!host.last_scan_at) return null;
	const at = `Last scan ${formatRelativeTime(host.last_scan_at)}`;
	if (scan?.status === "partial") return `${at}, incomplete`;
	if (scan?.status === "failed") return `${at}, the newest did not finish`;
	return at;
};

const VulnerabilitiesRow = ({ hostId, host, policyQuery }) => {
	const { hasModule } = useAuth();
	const { data: view } = useQuery({
		queryKey: vulnKeys.host(hostId),
		queryFn: () => vulnAPI.getHost(hostId),
		enabled: false,
	});
	const label = "Vulnerabilities";
	if (hostIsWindows(host) || hostIsFreeBSD(host))
		return (
			<Row
				label={label}
				state={{ label: "Not supported", badge: "badge-secondary" }}
			/>
		);
	if (!hasModule("pmvas"))
		return (
			<Row
				label={label}
				state={{ label: "Locked", badge: "badge-secondary", locked: true }}
			/>
		);
	const effective = policyQuery.data;
	if (!effective)
		return (
			<Row
				label={label}
				details={[policyQuery.isError && "Could not load the host's policy"]}
			/>
		);
	const on = effective.integrations?.vuln_scanning_enabled === true;
	return (
		<Row
			label={label}
			state={on ? ON : OFF}
			details={[
				on && lastScanText(view),
				sourceText(effective.sources?.["integrations.vuln_scanning_enabled"]),
			]}
		/>
	);
};

const GuestsRow = ({ onOpenGuests }) => (
	<li>
		<button
			type="button"
			onClick={onOpenGuests}
			className="group flex w-full items-center justify-between gap-3 py-2.5 text-left rounded focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-500"
		>
			<span className="min-w-0">
				<span className="block text-sm font-medium text-secondary-900 dark:text-white group-hover:underline">
					Hypervisor
				</span>
				<Detail text="See the guests on this node" />
			</span>
			<ChevronRight
				className="h-4 w-4 flex-shrink-0 text-secondary-500 dark:text-secondary-300"
				aria-hidden="true"
			/>
		</button>
	</li>
);

const COMPLIANCE_MODES = {
	disabled: "off",
	"on-demand": "on_demand",
	enabled: "scheduled",
};

const HostIntegrationsCard = ({
	query,
	hostId,
	host,
	nodeKnown,
	isHypervisor,
	onOpenGuests,
	onOpenPolicy,
}) => {
	const policyQuery = useQuery({
		queryKey: effectivePolicyQueryKey(hostId),
		queryFn: () => hostPolicyAPI.getEffective(hostId),
		enabled: Boolean(hostId),
	});
	const effective = policyQuery.data ?? {};
	const wanted = effective.integrations ?? {};
	const data = query.data?.data;
	const docker = Boolean(data?.integrations?.docker);
	const compliance = Boolean(data?.integrations?.compliance);
	const openscap = Boolean(data?.compliance_openscap_enabled);
	const bench = Boolean(data?.compliance_docker_bench_enabled);
	const from = (key, on) =>
		sourceWhenApplied(effective, `integrations.${key}`, wanted[key], on);
	return (
		<OverviewCard
			title="Enabled integrations"
			link={{ onClick: onOpenPolicy, label: "See the host's policy" }}
		>
			<LoadError query={query} what="the integrations" compact />
			<ul className="divide-y divide-secondary-200 dark:divide-secondary-700">
				{!failedToLoad(query) && data && (
					<>
						<Row
							label="Docker"
							state={docker ? ON : OFF}
							details={[from("docker_enabled", docker)]}
						/>
						<Row
							label="Compliance"
							state={compliance ? ON : OFF}
							details={[
								compliance && scanModeText(data.compliance_mode),
								from("compliance_mode", COMPLIANCE_MODES[data.compliance_mode]),
							]}
						/>
						{compliance && (
							<>
								<Row
									label="OpenSCAP"
									state={openscap ? ON : OFF}
									details={[from("openscap_enabled", openscap)]}
								/>
								<Row
									label="Docker Bench"
									state={bench ? ON : OFF}
									details={[from("docker_bench_enabled", bench)]}
								/>
							</>
						)}
					</>
				)}
				<VulnerabilitiesRow
					hostId={hostId}
					host={host}
					policyQuery={policyQuery}
				/>
				{isHypervisor && <GuestsRow onOpenGuests={onOpenGuests} />}
				{nodeKnown && (
					<HypervisorRow
						key={hostId}
						hostId={hostId}
						host={host}
						isHypervisor={isHypervisor}
					/>
				)}
			</ul>
		</OverviewCard>
	);
};

export default HostIntegrationsCard;
