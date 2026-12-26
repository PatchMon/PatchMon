import {
	keepPreviousData,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import { AlertTriangle, Link2, RefreshCw } from "lucide-react";
import { useState } from "react";
import { useToast } from "../../contexts/ToastContext";
import { dashboardAPI } from "../../utils/api";
import {
	hypervisorAPI,
	hypervisorKeys,
	hypervisorLinkQuery,
	invalidateHypervisor,
} from "../../utils/hypervisorApi";
import {
	apiErrorText,
	GUEST_STATES,
	guestState,
	guestTitle,
	hostLabel,
	onNode,
} from "../../utils/hypervisorText";
import PickerDialog from "../ui/PickerDialog";

const LIMIT = 50;

const useLinkMutation = (onClose) => {
	const queryClient = useQueryClient();
	const toast = useToast();
	return useMutation({
		mutationFn: ({ hostId, guest }) => hypervisorAPI.setLink(hostId, guest.id),
		onSuccess: (_data, { hostName, guest }) => {
			toast.success(`${hostName} is linked to ${guestTitle(guest)}`);
			onClose();
		},
		onSettled: () => {
			invalidateHypervisor(queryClient);
		},
	});
};

const GuestName = ({ guest }) => (
	<>
		{guestTitle(guest)}
		{guest.name && (
			<>
				{" "}
				<bdi>{guest.name}</bdi>
			</>
		)}
	</>
);

const guestOption = (guest, linkedId) => ({
	id: guest.id,
	guest,
	title: <GuestName guest={guest} />,
	detail: [
		guest.node?.name && `On ${guest.node.name}`,
		guest.node?.cluster_name && `cluster ${guest.node.cluster_name}`,
		GUEST_STATES[guest.state] && guest.state !== "unknown"
			? guestState(guest.state).label.toLowerCase()
			: "state unknown",
		guest.id === linkedId && "linked now",
	]
		.filter(Boolean)
		.join(", "),
});

const resultsOf = (query, options, more, fallback) => ({
	options,
	more,
	isLoading: query.isLoading,
	isFetching: query.isFetching,
	loadError: query.error ? apiErrorText(query.error, fallback) : null,
	retry: query.refetch,
});

export const ChooseGuestDialog = ({
	host,
	candidates = [],
	linkedId,
	onClose,
}) => {
	const [term, setTerm] = useState("");
	const name = hostLabel(host);
	const mutation = useLinkMutation(onClose);
	const query = useQuery({
		queryKey: hypervisorKeys.search(term, host?.id),
		queryFn: () =>
			hypervisorAPI.searchGuests({
				search: term || undefined,
				host_id: host?.id,
				unlinked: true,
				limit: LIMIT,
			}),
		placeholderData: keepPreviousData,
	});
	const guests = query.data?.guests ?? [];

	return (
		<PickerDialog
			title="Choose a guest"
			icon={Link2}
			intro={
				<>
					Which virtual machine or container is <bdi>{name}</bdi>? Guests that
					are already linked to another host are not listed.
				</>
			}
			searchLabel="Search by ID, name or hypervisor"
			term={term}
			onTermChange={setTerm}
			results={resultsOf(
				query,
				guests.map((g) => guestOption(g, linkedId)),
				(query.data?.total ?? 0) > guests.length,
				"Could not load the guests.",
			)}
			suggested={candidates.map((g) => guestOption(g, linkedId))}
			suggestedLabel="Matches this host"
			resultsLabel={candidates.length > 0 ? "Other guests" : "Guests"}
			emptyText="There are no guests left to link."
			confirmLabel="Link"
			busy={mutation.isPending}
			error={
				mutation.error &&
				apiErrorText(mutation.error, "Could not link this guest.")
			}
			onConfirm={({ guest }) =>
				mutation.mutate({ hostId: host.id, hostName: name, guest })
			}
			onClose={onClose}
		/>
	);
};

export const ChooseHostDialog = ({ guest, nodeId, onClose }) => {
	const [term, setTerm] = useState("");
	const [selectedId, setSelectedId] = useState(null);
	const mutation = useLinkMutation(onClose);
	const query = useQuery({
		queryKey: ["hostOptions", "guest-link", term],
		queryFn: () =>
			dashboardAPI
				.getHostOptions({ search: term || undefined, limit: LIMIT })
				.then((res) => res.data ?? []),
		placeholderData: keepPreviousData,
		staleTime: 30 * 1000,
	});
	const current = useQuery({
		...hypervisorLinkQuery(selectedId),
		enabled: Boolean(selectedId),
		staleTime: 0,
	});
	const hosts = query.data ?? [];

	return (
		<PickerDialog
			title={`Link ${guestTitle(guest)}`}
			icon={Link2}
			intro={
				<>
					Which PatchMon host is <GuestName guest={guest} />?
				</>
			}
			searchLabel="Search hosts"
			term={term}
			onTermChange={setTerm}
			results={resultsOf(
				query,
				hosts
					.filter((h) => h.id !== nodeId)
					.map((h) => ({
						id: h.id,
						name: hostLabel(h),
						title: <bdi>{hostLabel(h)}</bdi>,
						detail:
							h.hostname && h.hostname !== hostLabel(h) ? h.hostname : null,
					})),
				hosts.length >= LIMIT,
				"Could not load the hosts.",
			)}
			resultsLabel="Hosts"
			emptyText="There are no hosts to link."
			confirmLabel="Link"
			onSelectionChange={(option) => setSelectedId(option.id)}
			noteBusy={current.isFetching}
			renderNote={() =>
				current.isFetching ? (
					<p className="mt-1 flex items-center gap-2">
						<RefreshCw className="h-4 w-4 animate-spin" />
						Checking its current link
					</p>
				) : current.error ? (
					<p className="mt-1 text-warning-700 dark:text-warning-300">
						PatchMon could not check whether this host already has a link. If it
						has one, this replaces it.
					</p>
				) : current.data?.state === "linked" ? (
					<p className="mt-1 flex items-start gap-2 text-warning-700 dark:text-warning-300">
						<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0" />
						<span>
							This host is already linked to {guestTitle(current.data.guest)}
							{onNode(current.data.node)}. Linking it here replaces that link.
						</span>
					</p>
				) : null
			}
			busy={mutation.isPending}
			error={
				mutation.error &&
				apiErrorText(mutation.error, "Could not link this guest.")
			}
			onConfirm={(option) =>
				mutation.mutate({ hostId: option.id, hostName: option.name, guest })
			}
			onClose={onClose}
		/>
	);
};
