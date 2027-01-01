import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, ChevronRight } from "lucide-react";
import { useState } from "react";
import { useAuth } from "../../contexts/AuthContext";
import { hostFilterOptionsQuery } from "../../queries/pageQueries";
import {
	hypervisorAPI,
	hypervisorKeys,
	hypervisorLinkQuery,
} from "../../utils/hypervisorApi";
import {
	guestTitle,
	hostLabel,
	isInventoryStale,
	isWaiting,
	linkProblemText,
	stuckCode,
} from "../../utils/hypervisorText";
import HypervisorDialog from "./HypervisorDialog";

const VERIFY_POLL_MS = 5000;

const ATTENTION = { label: "Needs attention", badge: "badge-warning" };

const linkState = (link, name, stuck) => {
	const verified = link.trust === "verified";
	if (
		stuck ||
		link.state === "ambiguous" ||
		linkProblemText(link, name) ||
		(link.problem_code && !verified && !link.verifying) ||
		link.node?.online === false ||
		isInventoryStale(link.node?.reported_at)
	)
		return ATTENTION;
	if (link.state !== "linked")
		return { label: "Not linked", badge: "badge-secondary" };
	if (verified) return { label: "Verified", badge: "badge-success" };
	return link.verifying
		? { label: "Checking", badge: "badge-secondary" }
		: { label: "Linked", badge: "badge-secondary" };
};

const HypervisorRow = ({ hostId, host, isHypervisor }) => {
	const [open, setOpen] = useState(false);
	const { canManageHosts } = useAuth();
	const {
		data: link,
		isLoading,
		isError,
	} = useQuery({
		...hypervisorLinkQuery(hostId),
		enabled: Boolean(hostId),
		refetchInterval: ({ state }) =>
			state.data?.verifying ? VERIFY_POLL_MS : false,
	});
	const { data: filterOptions, isPending: optionsPending } = useQuery(
		hostFilterOptionsQuery,
	);
	const noHypervisors =
		Array.isArray(filterOptions?.hypervisors) &&
		filterOptions.hypervisors.length === 0;
	const quiet = !link || (link.state === "none" && !isWaiting(link));
	const hidden = quiet && (optionsPending || noHypervisors || isHypervisor);
	const { data: snapshots } = useQuery({
		queryKey: hypervisorKeys.snapshots(hostId),
		queryFn: () => hypervisorAPI.listSnapshots(hostId),
		staleTime: 30 * 1000,
		enabled: Boolean(link) && !hidden,
	});

	if (hidden) return null;

	const state = link
		? linkState(link, hostLabel(host), snapshots?.some(stuckCode))
		: isError
			? { label: "Could not load", badge: "badge-warning" }
			: null;
	const where = [link?.node?.name, link?.guest && guestTitle(link.guest)]
		.filter(Boolean)
		.join(", ");
	const detail =
		where ||
		(isLoading
			? "Loading"
			: link && canManageHosts()
				? "Choose its guest"
				: null);

	return (
		<li>
			<button
				type="button"
				onClick={() => setOpen(true)}
				aria-haspopup="dialog"
				className="group flex min-h-[44px] w-full items-center justify-between gap-3 py-1 lg:min-h-[1.75rem] text-left rounded focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-500"
			>
				<span className="flex min-w-0 items-baseline gap-2">
					<span className="flex-shrink-0 text-sm font-medium text-secondary-900 dark:text-white group-hover:underline">
						Runs on
					</span>
					{detail && (
						<bdi
							title={detail}
							className="min-w-0 text-xs [overflow-wrap:anywhere] lg:truncate text-secondary-600 dark:text-secondary-300"
						>
							{detail}
						</bdi>
					)}
				</span>
				<span className="flex flex-shrink-0 items-center gap-1">
					{state && (
						<span className={`${state.badge} gap-1 whitespace-nowrap`}>
							{state === ATTENTION && (
								<AlertTriangle className="h-3 w-3" aria-hidden="true" />
							)}
							{state.label}
						</span>
					)}
					<ChevronRight
						className="h-4 w-4 text-secondary-500 dark:text-secondary-300"
						aria-hidden="true"
					/>
				</span>
			</button>
			{open && (
				<HypervisorDialog
					hostId={hostId}
					host={host}
					onClose={() => setOpen(false)}
				/>
			)}
		</li>
	);
};

export default HypervisorRow;
