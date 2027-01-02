import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	Link2,
	RefreshCw,
	Server,
	Unlink,
	Wand2,
	X,
} from "lucide-react";
import { useId, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import { formatDate, formatRelativeTime } from "../../utils/api";
import {
	hypervisorAPI,
	hypervisorLinkQuery,
	invalidateHypervisor,
} from "../../utils/hypervisorApi";
import {
	apiErrorText,
	claimedNote,
	guestOnNode,
	guestState,
	guestTitle,
	hostLabel,
	idLabel,
	isClaimed,
	isInventoryStale,
	isWaiting,
	linkProblemText,
	METHOD_SENTENCES,
	moreGuests,
	onNode,
} from "../../utils/hypervisorText";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";
import HostSnapshots from "./HostSnapshots";
import HypervisorLogo from "./HypervisorLogo";
import { ChooseGuestDialog } from "./LinkGuestDialogs";
import VerifyLink from "./VerifyLink";

const TEXT = "text-sm text-secondary-700 dark:text-secondary-200";
const BUTTON =
	"btn-outline gap-2 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed";

const Warning = ({ children }) => (
	<div className="flex items-start gap-2 rounded-lg border border-warning-300 dark:border-warning-600 bg-warning-50 dark:bg-warning-900/20 p-3 text-sm text-warning-800 dark:text-warning-200">
		<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0" />
		<div className="min-w-0 [overflow-wrap:anywhere]">{children}</div>
	</div>
);

const LinkedGuest = ({ link }) => {
	const { node, guest } = link;
	const gone = link.problem === "gone";
	const matched = link.method === "manual" || link.problem !== "changed";
	const note = claimedNote(link);
	return (
		<div className="flex flex-col gap-2">
			{node && (
				<div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-secondary-900 dark:text-white">
					<HypervisorLogo platform={node.platform} className="h-5 w-5" />
					{node.host_id && node.name ? (
						<Link
							to={`/hosts/${encodeURIComponent(node.host_id)}?tab=guests`}
							className="font-medium text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 hover:underline [overflow-wrap:anywhere]"
						>
							<bdi>{node.name}</bdi>
						</Link>
					) : (
						node.name && (
							<bdi className="font-medium [overflow-wrap:anywhere]">
								{node.name}
							</bdi>
						)
					)}
					<span className="text-secondary-600 dark:text-secondary-300 [overflow-wrap:anywhere]">
						{node.platform_name}
						{node.cluster_name ? `, cluster ${node.cluster_name}` : ""}
					</span>
					{node.online === false && (
						<span className="badge-warning w-fit">Agent offline</span>
					)}
				</div>
			)}
			{guest && (
				<div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-secondary-900 dark:text-white">
					<span title={`${idLabel(guest)} ${guest.external_id}`}>
						{guestTitle(guest)}
					</span>
					{guest.name && (
						<bdi className="font-medium [overflow-wrap:anywhere]">
							{guest.name}
						</bdi>
					)}
					{!gone && (
						<span className={`${guestState(guest.state).badge} w-fit`}>
							{guestState(guest.state).label}
						</span>
					)}
				</div>
			)}
			{!gone && matched && (
				<p className={TEXT}>{METHOD_SENTENCES[link.method]}</p>
			)}
			{note && <p className={`${TEXT} [overflow-wrap:anywhere]`}>{note}</p>}
			{node && isInventoryStale(node.reported_at) && (
				<p className="text-sm text-secondary-600 dark:text-secondary-300 [overflow-wrap:anywhere]">
					{node.name || "The hypervisor"} last sent its guest list{" "}
					<span title={formatDate(node.reported_at)}>
						{formatRelativeTime(node.reported_at)}
					</span>
					, so this may be out of date.
				</p>
			)}
		</div>
	);
};

export const splitCandidates = (link) => {
	const candidates = link?.candidates ?? [];
	const own = link?.guest?.id;
	return {
		free: candidates.filter((g) => !g.host || g.id === own),
		held: candidates.filter((g) => g.host && g.id !== own),
	};
};

const HeldGuests = ({ held, canManage }) => (
	<div className={`${TEXT} [overflow-wrap:anywhere]`}>
		{held.map((guest) => (
			<p key={guest.id}>
				Not linked. {guestOnNode(guest)} matches this host, but it is already
				linked to{" "}
				{guest.host.id && guest.host.name ? (
					<Link
						to={`/hosts/${encodeURIComponent(guest.host.id)}`}
						className="font-medium text-primary-600 dark:text-primary-400 hover:underline"
					>
						<bdi>{guest.host.name}</bdi>
					</Link>
				) : (
					"another host"
				)}
				.
			</p>
		))}
		{canManage && (
			<p className="mt-1">
				If that link is wrong, unlink it on that host first. Otherwise this host
				may be a copy of it, and you can choose another guest.
			</p>
		)}
	</div>
);

const NotLinked = ({ link, canManage }) => {
	if (link.state === "ambiguous") {
		const { free, held } = splitCandidates(link);
		if (free.length === 0 && held.length > 0) {
			return <HeldGuests held={held} canManage={canManage} />;
		}
		const single = free.length === 1;
		return (
			<div className={`${TEXT} [overflow-wrap:anywhere]`}>
				<p>
					{single
						? `Not linked. ${guestOnNode(free[0])} matches this host, but ${held.length > 0 ? `${held.map((g) => guestOnNode(g)).join("; ")} does too` : "it matches another host too"}.`
						: `Not linked, because ${free.length > 1 ? `${free.length + (link.candidates_total ?? 0) - link.candidates.length} guests` : "more than one guest"} could be this host${free.length > 0 ? `: ${free.map((g) => guestOnNode(g)).join("; ")}${moreGuests(link)}` : ""}.`}
				</p>
				<p className="mt-1">
					{canManage
						? single
							? "Choose it if this is the right host."
							: "Choose the right one."
						: "Someone who can manage hosts needs to choose the right one."}
				</p>
			</div>
		);
	}
	if (link.state === "unlinked") {
		return (
			<p className={TEXT}>
				Not linked. Someone unlinked this host, so PatchMon does not link it
				automatically.
			</p>
		);
	}
	return (
		<p className={TEXT}>
			Not linked. This is normal for a physical machine, and for a guest on a
			hypervisor that does not send PatchMon its guest list.
		</p>
	);
};

const HypervisorDialog = ({ hostId, host, onClose }) => {
	const titleId = useId();
	const panelRef = useRef(null);
	useDialogFocus(panelRef, { isOpen: true, onClose });
	const queryClient = useQueryClient();
	const confirm = useConfirm();
	const toast = useToast();
	const { canManageHosts } = useAuth();
	const canManage = canManageHosts();
	const [choosing, setChoosing] = useState(false);
	const {
		data: link,
		isLoading,
		error,
		refetch,
	} = useQuery({ ...hypervisorLinkQuery(hostId), enabled: Boolean(hostId) });
	const name = hostLabel(host);

	const settled = () => invalidateHypervisor(queryClient);
	const detect = useMutation({
		mutationFn: async () => {
			await hypervisorAPI.detect(hostId);
			return hypervisorAPI.getLink(hostId);
		},
		onSuccess: (next) => {
			queryClient.setQueryData(hypervisorLinkQuery(hostId).queryKey, next);
			if (next.state === "linked" && next.problem) {
				toast.warning("No better match found. The link stays as it was.");
			} else if (next.state === "linked" && next.guest) {
				toast.success(`${name} is linked to ${guestTitle(next.guest)}`);
			} else if (next.state === "ambiguous") {
				toast.warning(`${name} could not be linked automatically`);
			} else {
				toast.info("No matching guest found");
			}
		},
		onError: (err) => toast.error(apiErrorText(err, "Could not detect again")),
		onSettled: settled,
	});
	const unlink = useMutation({
		mutationFn: () => hypervisorAPI.removeLink(hostId),
		onSuccess: () => toast.success(`${name} is unlinked`),
		onError: (err) =>
			toast.error(apiErrorText(err, "Could not unlink this host")),
		onSettled: settled,
	});
	const busy = detect.isPending || unlink.isPending;

	const askUnlink = async () => {
		const ok = await confirm({
			title: "Unlink this host",
			subtitle: null,
			message: `${link.guest ? `${name} will no longer be shown as ${guestTitle(link.guest)}${onNode(link.node)}.` : `PatchMon will no longer wait for the guest of ${name}.`} PatchMon will not link it again by itself. You can choose a guest or detect again at any time.`,
			confirmLabel: "Unlink",
		});
		if (ok) unlink.mutate();
	};

	const waiting = isWaiting(link);

	const linked = link?.state === "linked";
	const { free, held } = splitCandidates(link);
	const onlyHeld = free.length === 0 && held.length > 0;
	const problem = linked || waiting ? linkProblemText(link, name) : null;
	const claimed = isClaimed(link);
	const change = linked && !(claimed && problem);

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120] p-4">
				<button
					type="button"
					onClick={onClose}
					className="fixed inset-0 cursor-default"
					tabIndex={-1}
					aria-hidden="true"
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-2xl w-full relative z-10 max-h-[85vh] flex flex-col"
				>
					<div className="px-4 sm:px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex items-center justify-between gap-3">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
						>
							<Server className="h-5 w-5 flex-shrink-0 text-primary-600" />
							Linked hypervisor
						</h3>
						<button
							type="button"
							onClick={onClose}
							aria-label="Close dialog"
							className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<div className="px-4 sm:px-6 py-4 flex-1 overflow-y-auto">
						{isLoading ? (
							<p className={`flex items-center gap-2 ${TEXT}`}>
								<RefreshCw className="h-4 w-4 animate-spin" />
								Loading
							</p>
						) : link ? (
							<div className="flex flex-col gap-3">
								{problem && (
									<Warning>
										<p className="font-medium">{problem.text}</p>
										{canManage && <p className="mt-1">{problem.fix}</p>}
									</Warning>
								)}
								{linked && <LinkedGuest link={link} />}
								{link.guest && link.problem !== "gone" && (
									<VerifyLink
										key={link.guest.id}
										hostId={hostId}
										hostName={name}
										link={link}
										canManage={canManage}
									/>
								)}
								{!linked && !waiting && (
									<NotLinked link={link} canManage={canManage} />
								)}
								<HostSnapshots hostId={hostId} />
							</div>
						) : (
							<div className="flex flex-wrap items-center gap-3 text-sm text-danger-700 dark:text-danger-300">
								<span role="alert">
									{apiErrorText(error, "Could not load the linked hypervisor.")}
								</span>
								<button
									type="button"
									onClick={() => refetch()}
									className={BUTTON}
								>
									Try again
								</button>
							</div>
						)}
					</div>
					{canManage && link && (
						<div className="px-4 sm:px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex flex-wrap justify-end gap-2">
							{(linked ? problem && !claimed : !onlyHeld) && (
								<button
									type="button"
									onClick={() => detect.mutate()}
									disabled={busy}
									className={BUTTON}
								>
									{detect.isPending ? (
										<RefreshCw className="h-4 w-4 animate-spin" />
									) : (
										<Wand2 className="h-4 w-4" />
									)}
									Detect again
								</button>
							)}
							<button
								type="button"
								onClick={() => setChoosing(true)}
								disabled={busy}
								aria-label={
									change ? "Change the linked guest" : "Choose a guest to link"
								}
								className={BUTTON}
							>
								<Link2 className="h-4 w-4" />
								{change ? "Change" : "Choose"}
							</button>
							{(linked || waiting) && (
								<button
									type="button"
									onClick={askUnlink}
									disabled={busy}
									className={BUTTON}
								>
									<Unlink className="h-4 w-4" />
									Unlink
								</button>
							)}
						</div>
					)}
				</div>
			</div>
			{choosing && (
				<ChooseGuestDialog
					host={{ ...host, id: hostId }}
					candidates={claimed && !problem ? [] : free}
					linkedId={link?.guest?.id}
					onClose={() => setChoosing(false)}
				/>
			)}
		</ModalPortal>
	);
};

export default HypervisorDialog;
