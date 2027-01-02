import { useQuery } from "@tanstack/react-query";
import { ChevronRight, Lock } from "lucide-react";
import { useAuth } from "../../contexts/AuthContext";
import { vulnAPI, vulnKeys } from "../../ee/vulnerabilities/vulnApi";
import { formatRelativeTime } from "../../utils/api";
import { hostIsFreeBSD, hostIsWindows } from "../../utils/hostPlatform";
import { effectivePolicyQueryKey, hostPolicyAPI } from "../../utils/hostPolicy";
import { failedToLoad } from "../../utils/loadErrors";
import LoadError from "../LoadError";
import Tooltip from "../ui/Tooltip";
import HypervisorRow from "./HypervisorRow";
import OverviewCard from "./OverviewCard";

const ON = { label: "On", badge: "badge-success" };
const OFF = { label: "Off", badge: "badge-secondary" };

const ROW =
	"flex items-center justify-between gap-3 min-h-[44px] lg:min-h-[1.75rem] py-1";
const LABEL =
	"flex-shrink-0 text-sm font-medium text-secondary-900 dark:text-white";
const DETAIL = "text-xs text-secondary-600 dark:text-secondary-300";

const Row = ({ label, state, short, full }) => {
	const text = (short ?? []).filter(Boolean).join(", ");
	return (
		<li className={ROW}>
			<span className="flex min-w-0 items-baseline gap-2">
				<span className={LABEL}>{label}</span>
				{text && (
					<Tooltip
						content={(full ?? short).filter(Boolean).join(". ")}
						className="[overflow-wrap:anywhere]"
					>
						<button
							type="button"
							className={`min-w-0 cursor-default truncate rounded text-left focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 ${DETAIL}`}
						>
							{text}
						</button>
					</Tooltip>
				)}
			</span>
			{state && (
				<span
					className={`${state.badge} flex-shrink-0 gap-1 whitespace-nowrap`}
				>
					{state.locked && <Lock className="h-3 w-3" aria-hidden="true" />}
					{state.label}
				</span>
			)}
		</li>
	);
};

export const scanModeText = (mode) =>
	mode === "on-demand" ? "On demand only" : "Scheduled scans";

const policySource = (source) => {
	switch (source?.kind) {
		case "host_lock":
			return {
				short: "Blocked on the host",
				full: "Blocked by policy.yaml on the host",
			};
		case "default":
			return source.policy_id
				? { short: "Default", full: "From the default policy" }
				: null;
		case "host":
		case "group":
			if (!source.policy_id)
				return { short: "This host", full: "Set on this host" };
			return source.policy_name
				? {
						short: source.policy_name,
						full: `From policy ${source.policy_name}`,
					}
				: { short: "Policy", full: "From its policy" };
		default:
			return null;
	}
};

// The switch and the policy differ while a change is on its way to the agent.
const sourceWhenApplied = (effective, key, wanted, on) =>
	(wanted ?? null) !== null && wanted === on
		? policySource(effective.sources?.[key])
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
				short={[policyQuery.isError && "Could not load the policy"]}
			/>
		);
	const on = effective.integrations?.vuln_scanning_enabled === true;
	const source = policySource(
		effective.sources?.["integrations.vuln_scanning_enabled"],
	);
	const scan = on && lastScanText(view);
	return (
		<Row
			label={label}
			state={on ? ON : OFF}
			short={[source?.short, scan]}
			full={[source?.full, scan]}
		/>
	);
};

const GuestsRow = ({ onOpenGuests }) => (
	<li>
		<button
			type="button"
			onClick={onOpenGuests}
			className={`group w-full text-left rounded focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-500 ${ROW}`}
		>
			<span className="flex min-w-0 items-baseline gap-2">
				<span className={`${LABEL} group-hover:underline`}>Hypervisor</span>
				<span className={`truncate ${DETAIL}`}>See its guests</span>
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
	const dockerFrom = from("docker_enabled", docker);
	const complianceFrom = from(
		"compliance_mode",
		COMPLIANCE_MODES[data?.compliance_mode],
	);
	const openscapFrom = from("openscap_enabled", openscap);
	const benchFrom = from("docker_bench_enabled", bench);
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
							short={[dockerFrom?.short]}
							full={[dockerFrom?.full]}
						/>
						<Row
							label="Compliance"
							state={compliance ? ON : OFF}
							short={[
								complianceFrom?.short,
								compliance &&
									(data.compliance_mode === "on-demand"
										? "on demand"
										: "scheduled"),
								compliance && openscap && "OpenSCAP",
							]}
							full={[
								complianceFrom?.full,
								compliance && scanModeText(data.compliance_mode),
								compliance && openscap && "OpenSCAP is on",
								compliance && !bench && "Docker Bench is off",
							]}
						/>
						{compliance && !openscap && (
							<Row
								label="OpenSCAP"
								state={OFF}
								short={[openscapFrom?.short]}
								full={[openscapFrom?.full]}
							/>
						)}
						{compliance && bench && (
							<Row
								label="Docker Bench"
								state={ON}
								short={[benchFrom?.short]}
								full={[benchFrom?.full]}
							/>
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
