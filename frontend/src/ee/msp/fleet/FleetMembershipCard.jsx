import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useAuth } from "../../../contexts/AuthContext";
import { useConfirm } from "../../../contexts/ConfirmContext";
import { useToast } from "../../../contexts/ToastContext";
import { licenseStatusQuery } from "../../../queries/pageQueries";
import { formatDate, formatRelativeTime } from "../../../utils/api";
import { LICENSE_QUERY_KEY } from "../../../utils/license";
import FleetNotice from "./FleetNotice";
import { fleetMembershipQuery, membershipAPI } from "./fleetApi";
import {
	endedText,
	joinErrorText,
	lastJoinText,
	notToldText,
	reportErrorText,
} from "./fleetText";
import JoinFleetDialog, { ShareList } from "./JoinFleetDialog";
import ProvidedTerms from "./ProvidedTerms";
import { clockIsExplained, leaveText, memberLicenceText } from "./providedText";
import ShareClientTotals from "./ShareClientTotals";

const REFRESH_MS = { joining: 5 * 1000, joined: 60 * 1000 };

const MUTED = "text-sm text-secondary-600 dark:text-secondary-300";
const BUTTON =
	"min-h-[44px] gap-2 disabled:cursor-not-allowed disabled:opacity-50";

const Fact = ({ label, title, children }) => (
	<div>
		<dt className="text-sm text-secondary-500 dark:text-secondary-400">
			{label}
		</dt>
		<dd
			title={title}
			className="text-sm text-secondary-900 [overflow-wrap:anywhere] dark:text-white"
		>
			{children}
		</dd>
	</div>
);

const Joined = ({ membership }) => {
	const { home, reports, licence } = membership;
	return (
		<div className="flex flex-col gap-3">
			<p className={MUTED}>
				This server sends a summary to{" "}
				<span className="font-medium text-secondary-900 [overflow-wrap:anywhere] dark:text-white">
					{home.host}
				</span>
				{home.name && (
					<span className="[overflow-wrap:anywhere]">
						, which calls itself {home.name}
						{!home.name_verified && " (not verified)"}
					</span>
				)}
				.
			</p>
			{reports?.last_error && (
				<FleetNotice>
					{reportErrorText(reports.last_error, home.host)}
				</FleetNotice>
			)}
			{licence && <MemberLicence licence={licence} home={home} />}
			<dl className="grid grid-cols-1 gap-3 sm:grid-cols-3">
				<Fact label="Joined" title={formatDate(membership.joined_at)}>
					{formatRelativeTime(membership.joined_at)}
					{membership.joined_with === "env" && ", with PATCHMON_FLEET_JOIN"}
				</Fact>
				<Fact
					label="Last report"
					title={reports?.last_ok_at ? formatDate(reports.last_ok_at) : null}
				>
					{reports?.last_ok_at
						? formatRelativeTime(reports.last_ok_at)
						: "None yet"}
				</Fact>
				{reports?.next_at && (
					<Fact label="Next report" title={formatDate(reports.next_at)}>
						{Date.parse(reports.next_at) > Date.now()
							? formatRelativeTime(reports.next_at)
							: "Due now"}
					</Fact>
				)}
			</dl>
			<ShareClientTotals membership={membership} />
			<details className="text-sm">
				<summary className="cursor-pointer py-3 font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 md:py-0">
					What is shared
				</summary>
				<div className="mt-2">
					<ShareList shares={membership.shares} />
				</div>
			</details>
			{licence && membership.joined_with === "env" && (
				<ProvidedTerms name={home.name || home.host} />
			)}
		</div>
	);
};

const MemberLicence = ({ licence, home }) => {
	const { data: status } = useQuery(licenseStatusQuery);
	const about = memberLicenceText(licence, home.host, clockIsExplained(status));
	return about ? (
		<FleetNotice tone={about.problem ? "warning" : "info"}>
			<p>{about.text}</p>
			{about.problem && <p className="mt-1">{about.problem}</p>}
		</FleetNotice>
	) : null;
};

const TITLES = { joining: "Joining a fleet", joined: "Fleet" };

const FleetMembershipCard = () => {
	const queryClient = useQueryClient();
	const confirm = useConfirm();
	const toast = useToast();
	const allowed = useAuth().hasPermission("can_manage_license");
	const [entering, setEntering] = useState(false);
	const {
		data: membership,
		error,
		refetch,
	} = useQuery({
		...fleetMembershipQuery,
		enabled: allowed,
		refetchInterval: (query) => REFRESH_MS[query.state.data?.state] ?? false,
	});
	const leave = useMutation({
		mutationFn: membershipAPI.leave,
		onSuccess: (next) => {
			queryClient.setQueryData(fleetMembershipQuery.queryKey, next);
			toast.success(
				membership.state === "joining"
					? "Join cancelled. To join later, ask for a new code."
					: "Left the fleet",
			);
		},
		onError: (failure) =>
			toast.error(joinErrorText(failure, "Could not leave the fleet.")),
		onSettled: () =>
			queryClient.invalidateQueries({
				queryKey: fleetMembershipQuery.queryKey,
			}),
	});

	const inFleet = membership && membership.state === "joined";
	const wasInFleet = useRef();
	useEffect(() => {
		const before = wasInFleet.current;
		wasInFleet.current = inFleet;
		if (before !== undefined && before !== inFleet) {
			queryClient.invalidateQueries({ queryKey: LICENSE_QUERY_KEY });
		}
	}, [inFleet, queryClient]);

	if (!allowed || error?.response?.status === 404) return null;
	if (!membership) {
		return error ? (
			<FleetNotice role="alert">
				<p>
					{joinErrorText(
						error,
						"Could not check if this server is in a fleet.",
					)}
				</p>
				<button
					type="button"
					onClick={() => refetch()}
					className="mt-1 min-h-[44px] font-medium underline md:min-h-0"
				>
					Check again
				</button>
			</FleetNotice>
		) : null;
	}
	if (!membership.available) return null;

	const { state, home, last, join_error: joinError } = membership;

	const askToLeave = async () => {
		const agreed = await confirm({
			title: "Leave this fleet?",
			subtitle: null,
			message: leaveText(membership),
			confirmLabel: "Leave fleet",
		});
		if (agreed) leave.mutate();
	};

	return (
		<div className="card flex flex-col gap-3 p-4 sm:p-6">
			<div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
				<div className="flex min-w-0 flex-col gap-1">
					<h2 className="text-lg font-medium text-secondary-900 dark:text-white">
						{TITLES[state] ?? "Join a fleet"}
					</h2>
					{state === "none" && (
						<p className={MUTED}>
							If an IT provider looks after this server, their join code lets
							them see its host and update counts.
						</p>
					)}
					{state === "joining" && (
						<p className={MUTED}>
							Waiting for an answer from{" "}
							<span className="font-medium [overflow-wrap:anywhere]">
								{home.host}
							</span>
							.
						</p>
					)}
				</div>
				<div className="flex flex-shrink-0 flex-wrap gap-2">
					{state !== "joined" && (
						<button
							type="button"
							onClick={() => setEntering(true)}
							className={`btn-outline ${BUTTON}`}
						>
							{state === "joining" ? "Enter the code again" : "Join a fleet"}
						</button>
					)}
					{state !== "none" && (
						<button
							type="button"
							onClick={state === "joining" ? () => leave.mutate() : askToLeave}
							disabled={leave.isPending}
							className={`btn-outline ${BUTTON} ${state === "joined" ? "text-danger-600 dark:text-danger-400" : ""}`}
						>
							{leave.isPending && (
								<RefreshCw className="h-4 w-4 animate-spin" />
							)}
							{state === "joining" ? "Cancel joining" : "Leave fleet"}
						</button>
					)}
				</div>
			</div>
			{joinError && state !== "joined" && (
				<FleetNotice>
					{state === "joining" ? "No success yet" : "Could not join"}:{" "}
					{lastJoinText(joinError)}
				</FleetNotice>
			)}
			{last && state === "none" && <p className={MUTED}>{endedText(last)}</p>}
			{state === "none" && notToldText(last) && (
				<FleetNotice>{notToldText(last)}</FleetNotice>
			)}
			{state === "joined" && <Joined membership={membership} />}
			{entering && <JoinFleetDialog onClose={() => setEntering(false)} />}
		</div>
	);
};

export default FleetMembershipCard;
