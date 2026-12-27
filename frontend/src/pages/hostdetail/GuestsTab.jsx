import {
	keepPreviousData,
	useMutation,
	useQuery,
	useQueryClient,
} from "@tanstack/react-query";
import {
	AlertTriangle,
	BadgeCheck,
	Link2,
	RefreshCw,
	Search,
	Server,
	ShieldCheck,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import HostSnapshots from "../../components/host/HostSnapshots";
import { ChooseHostDialog } from "../../components/host/LinkGuestDialogs";
import Pager from "../../components/policies/Pager";
import SegmentedControl from "../../components/ui/SegmentedControl";
import TableShell from "../../components/ui/TableShell";
import { useAuth } from "../../contexts/AuthContext";
import { useToast } from "../../contexts/ToastContext";
import { useTick } from "../../hooks/useTick";
import { formatDate, formatRelativeTime } from "../../utils/api";
import {
	hypervisorAPI,
	hypervisorKeys,
	invalidateHypervisor,
} from "../../utils/hypervisorApi";
import {
	apiErrorText,
	guestState,
	guestTitle,
	hostLabel,
	hostsCount,
	idLabel,
	isInventoryStale,
	KIND_LABELS,
	METHOD_LABELS,
	platformText,
	verifyEntryInfo,
} from "../../utils/hypervisorText";

const PAGE_SIZE = 50;
const FILTERS = [
	{ value: "all", label: "All" },
	{ value: "with", label: "With PatchMon" },
	{ value: "without", label: "Without" },
];
const TH =
	"px-3 sm:px-4 py-2 text-left text-xs font-medium text-secondary-500 dark:text-white whitespace-nowrap";
const TD = "px-3 sm:px-4 py-2 text-sm text-secondary-900 dark:text-white";

const Notice = ({ children }) => (
	<div className="flex items-start gap-2 rounded-lg border border-warning-300 dark:border-warning-600 bg-warning-50 dark:bg-warning-900/20 p-3 text-sm text-warning-800 dark:text-warning-200">
		<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0" />
		<div className="min-w-0 [overflow-wrap:anywhere]">{children}</div>
	</div>
);

const HostLink = ({ host, className = "" }) =>
	host ? (
		<Link
			to={`/hosts/${encodeURIComponent(host.id)}`}
			className={`text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline [overflow-wrap:anywhere] ${className}`}
		>
			<bdi>{host.name}</bdi>
		</Link>
	) : (
		<span className="text-secondary-600 dark:text-secondary-300">None</span>
	);

const LinkButton = ({ guest, onLink }) => (
	<button
		type="button"
		onClick={() => onLink(guest)}
		aria-label={`Link ${[guestTitle(guest), guest.name].filter(Boolean).join(" ")} to a host`}
		className="btn-outline gap-1.5 px-3 py-1 text-xs min-h-[44px] md:min-h-0"
	>
		<Link2 className="h-3.5 w-3.5" />
		Link
	</button>
);

const LinkMethod = ({ guest }) => (
	<span className="inline-flex flex-wrap items-center gap-x-1.5">
		{METHOD_LABELS[guest.method]}
		{guest.trust === "verified" ? (
			<span className="inline-flex items-center gap-1 text-success-700 dark:text-success-300">
				<BadgeCheck className="h-4 w-4 flex-shrink-0" />
				Verified
			</span>
		) : (
			<span className="text-secondary-600 dark:text-secondary-300">
				Not verified
			</span>
		)}
	</span>
);

const StateBadge = ({ state }) => (
	<span className={`${guestState(state).badge} w-fit`}>
		{guestState(state).label}
	</span>
);

const GuestList = ({ hostId, host, platform }) => {
	const { canManageHosts } = useAuth();
	const canManage = canManageHosts();
	const now = useTick(60000);
	const [searchParams, setSearchParams] = useSearchParams();
	const [linking, setLinking] = useState(null);
	const wanted = searchParams.get("guest_filter");
	const filter = FILTERS.some((f) => f.value === wanted) ? wanted : "all";
	const search = (searchParams.get("guest_search") || "").trim();
	const page = Math.max(
		1,
		Number.parseInt(searchParams.get("guest_page"), 10) || 1,
	);
	const [text, setText] = useState(search);

	const update = useCallback(
		(changes) =>
			setSearchParams(
				(prev) => {
					const next = new URLSearchParams(prev);
					for (const [key, value] of Object.entries(changes)) {
						if (value) next.set(key, String(value));
						else next.delete(key);
					}
					return next;
				},
				{ replace: true },
			),
		[setSearchParams],
	);

	useEffect(() => {
		const trimmed = text.trim();
		if (trimmed === search) return undefined;
		const timer = setTimeout(
			() => update({ guest_search: trimmed, guest_page: null }),
			400,
		);
		return () => clearTimeout(timer);
	}, [text, search, update]);

	const params = {
		filter,
		search: search || undefined,
		limit: PAGE_SIZE,
		offset: (page - 1) * PAGE_SIZE,
	};
	const { data, isLoading, error, refetch } = useQuery({
		queryKey: [...hypervisorKeys.guests(hostId), "list", params],
		queryFn: () => hypervisorAPI.listNodeGuests(hostId, params),
		placeholderData: keepPreviousData,
		refetchInterval: 60 * 1000,
	});

	const toast = useToast();
	const queryClient = useQueryClient();
	const verifyAll = useMutation({
		mutationFn: () => hypervisorAPI.verifyAll(hostId),
		onSuccess: (result) => {
			const n = result?.queued ?? 0;
			const skipped = result?.not_ready ?? [];
			if (skipped.length > 0) {
				const { text, fix } = verifyEntryInfo(skipped[0], platform);
				toast.warning(
					`${hostsCount(skipped.length)} could not be checked. ${[text, fix].filter(Boolean).join(" ")}`,
				);
			}
			if (n === 0 && skipped.length > 0) return;
			if (n === 0) toast.info("There are no links left to verify.");
			else
				toast.success(
					`Checking ${n} ${n === 1 ? "link" : "links"}. The list updates as the answers come in.`,
				);
		},
		onError: (err) =>
			toast.error(apiErrorText(err, "Could not verify the links")),
		onSettled: () => invalidateHypervisor(queryClient),
	});

	const name = hostLabel(host);
	const guests = data?.guests ?? [];
	const matching = data?.matching ?? 0;
	const lastPage = Math.max(1, Math.ceil(matching / PAGE_SIZE));
	useEffect(() => {
		if (data && page > lastPage) {
			update({ guest_page: lastPage > 1 ? lastPage : null });
		}
	}, [data, page, lastPage, update]);

	if (isLoading) {
		return (
			<div className="flex items-center justify-center h-32">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}
	if (error && !data) {
		return (
			<div
				role="alert"
				className="bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-4 text-sm text-danger-800 dark:text-danger-200"
			>
				<p>{apiErrorText(error, "Could not load the guests.")}</p>
				<button
					type="button"
					onClick={() => refetch()}
					className="mt-2 btn-danger text-xs min-h-[44px] md:min-h-0"
				>
					Try again
				</button>
			</div>
		);
	}
	if (!data?.reported_at) {
		return (
			<div className="text-center py-8">
				<Server className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
				<p className="text-secondary-600 dark:text-white">
					This host has not sent a guest list. Only hypervisors have one.
				</p>
			</div>
		);
	}
	if (data.inventory_allowed === false) {
		return (
			<Notice>
				<p className="font-medium">{name} does not share its guest list.</p>
				<p className="mt-1">
					To share it, sign in to {name} as root and set this line in{" "}
					<code className="font-mono text-xs">
						{platformText(platform).policyPath}
					</code>
					:{" "}
					<code className="font-mono text-xs">allow_guest_inventory: true</code>
				</p>
			</Notice>
		);
	}

	const label = guests.length > 0 ? idLabel(guests[0]) : "ID";

	return (
		<div className="flex flex-col gap-4">
			{data.left_out > 0 && (
				<Notice>
					<p className="font-medium">
						{data.left_out === 1
							? `1 guest of ${name} is missing or out of date here.`
							: `${data.left_out} guests of ${name} are missing or out of date here.`}
					</p>
					<p className="mt-1">
						There is no room for them. One node can have 10,000 MAC addresses,
						and all nodes together 20,000 guests with 100,000 MAC addresses.
					</p>
				</Notice>
			)}
			<div className="flex flex-col lg:flex-row lg:items-center justify-between gap-3">
				<div>
					<p className="text-sm font-medium text-secondary-900 dark:text-white">
						{data.with_host} of {data.total}{" "}
						{data.total === 1 ? "guest has" : "guests have"} PatchMon
					</p>
					<p className="text-xs text-secondary-600 dark:text-secondary-300">
						Guest list updated{" "}
						<span title={formatDate(data.reported_at)}>
							{formatRelativeTime(data.reported_at)}
						</span>
					</p>
				</div>
				<div className="flex flex-col sm:flex-row sm:flex-wrap sm:items-center gap-2">
					{canManage && data.with_host > 0 && (
						<button
							type="button"
							onClick={() => verifyAll.mutate()}
							disabled={verifyAll.isPending}
							title="PatchMon needs a verified link before it takes snapshots of a guest"
							className="btn-outline gap-2 self-start min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{verifyAll.isPending ? (
								<RefreshCw className="h-4 w-4 animate-spin" />
							) : (
								<ShieldCheck className="h-4 w-4" />
							)}
							Verify all links
						</button>
					)}
					<SegmentedControl
						ariaLabel="Show guests"
						value={filter}
						options={FILTERS}
						onChange={(value) =>
							update({
								guest_filter: value === "all" ? null : value,
								guest_page: null,
							})
						}
						className="self-start"
					/>
					<div className="relative sm:w-64">
						<Search className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-secondary-400 dark:text-white" />
						<input
							type="search"
							value={text}
							onChange={(e) => setText(e.target.value)}
							maxLength={100}
							aria-label="Search guests by ID or name"
							placeholder="Search by ID or name"
							className="input pl-10 min-h-[44px] md:min-h-0"
						/>
					</div>
				</div>
			</div>

			{data.snapshots_allowed === false && (
				<div className="text-sm text-secondary-600 dark:text-secondary-300 [overflow-wrap:anywhere]">
					{name} does not allow PatchMon to take snapshots. To allow them, sign
					in to {name} as root and set this line in{" "}
					<code className="font-mono text-xs">
						{platformText(platform).policyPath}
					</code>
					:{" "}
					<code className="font-mono text-xs">allow_guest_snapshots: true</code>
				</div>
			)}

			{isInventoryStale(data.reported_at, now) && (
				<Notice>
					{name} has not sent its guest list for over an hour, so this may be
					out of date. Check the agent on {name}.
				</Notice>
			)}

			{guests.length === 0 ? (
				<div className="text-center py-8">
					{data.total === 0 ? (
						<Server className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
					) : (
						<Search className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
					)}
					<p className="text-secondary-600 dark:text-white">
						{data.total === 0
							? data.left_out > 0
								? "No guests of this hypervisor are stored"
								: "This hypervisor has no guests"
							: "No guests match your search or filter"}
					</p>
				</div>
			) : (
				<>
					<ul className="md:hidden flex flex-col gap-3" data-glass-table>
						{guests.map((guest) => (
							<li
								key={guest.id}
								className="rounded-lg border border-secondary-200 dark:border-secondary-600 p-3 flex flex-col gap-2 text-sm text-secondary-900 dark:text-white"
							>
								<div className="flex items-start justify-between gap-2">
									<div className="min-w-0">
										<bdi className="block font-medium [overflow-wrap:anywhere]">
											{guest.name}
										</bdi>
										<span className="text-xs text-secondary-600 dark:text-secondary-300">
											{KIND_LABELS[guest.kind]}, {idLabel(guest)}{" "}
											{guest.external_id}
										</span>
									</div>
									<StateBadge state={guest.state} />
								</div>
								<div className="flex flex-wrap items-center justify-between gap-2">
									<div className="min-w-0">
										<span className="text-secondary-600 dark:text-secondary-300">
											PatchMon host:{" "}
										</span>
										<HostLink
											host={guest.host}
											className="inline-flex items-center min-h-[44px]"
										/>
										{guest.host && (
											<span className="block text-xs text-secondary-600 dark:text-secondary-300">
												Link: <LinkMethod guest={guest} />
											</span>
										)}
									</div>
									{!guest.host && canManage && (
										<LinkButton guest={guest} onLink={setLinking} />
									)}
								</div>
							</li>
						))}
					</ul>
					<TableShell className="hidden md:block" unbounded>
						<table className="min-w-full divide-y divide-secondary-200 dark:divide-secondary-600">
							<thead className="bg-secondary-50 dark:bg-secondary-700">
								<tr>
									{[
										label,
										"Name",
										"Type",
										"State",
										"PatchMon host",
										"Link",
									].map((heading) => (
										<th key={heading} scope="col" className={TH}>
											{heading}
										</th>
									))}
								</tr>
							</thead>
							<tbody className="bg-white dark:bg-secondary-800 divide-y divide-secondary-200 dark:divide-secondary-600">
								{guests.map((guest) => (
									<tr
										key={guest.id}
										className="hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
									>
										<td className={`${TD} font-mono whitespace-nowrap`}>
											{guest.external_id}
										</td>
										<td className={`${TD} max-w-xs [overflow-wrap:anywhere]`}>
											<bdi>{guest.name}</bdi>
										</td>
										<td className={`${TD} whitespace-nowrap`}>
											{KIND_LABELS[guest.kind]}
										</td>
										<td className={`${TD} whitespace-nowrap`}>
											<StateBadge state={guest.state} />
										</td>
										<td className={`${TD} max-w-xs`}>
											<HostLink host={guest.host} />
										</td>
										<td className={`${TD} whitespace-nowrap`}>
											{guest.host ? (
												<LinkMethod guest={guest} />
											) : canManage ? (
												<LinkButton guest={guest} onLink={setLinking} />
											) : (
												<span className="text-secondary-600 dark:text-secondary-300">
													Not linked
												</span>
											)}
										</td>
									</tr>
								))}
							</tbody>
						</table>
					</TableShell>
					<Pager
						offset={(page - 1) * PAGE_SIZE}
						limit={PAGE_SIZE}
						total={matching}
						noun={matching === 1 ? "guest" : "guests"}
						onChange={(offset) =>
							update({
								guest_page: offset > 0 ? offset / PAGE_SIZE + 1 : null,
							})
						}
					/>
				</>
			)}
			{linking && (
				<ChooseHostDialog
					guest={linking}
					nodeId={hostId}
					onClose={() => setLinking(null)}
				/>
			)}
		</div>
	);
};

const GuestsTab = (props) => (
	<>
		<GuestList {...props} />
		<HostSnapshots hostId={props.hostId} ofDeletedHosts />
	</>
);

export default GuestsTab;
