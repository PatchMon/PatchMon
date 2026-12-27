import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	BadgeCheck,
	RefreshCw,
	ShieldCheck,
	X,
} from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { useToast } from "../../contexts/ToastContext";
import { formatDate } from "../../utils/api";
import {
	hypervisorAPI,
	hypervisorKeys,
	hypervisorLinkQuery,
	invalidateHypervisor,
} from "../../utils/hypervisorApi";
import {
	apiErrorText,
	guestTitle,
	idLabel,
	isVerifyReason,
	onNode,
	verifyEndedReason,
	verifyReason,
} from "../../utils/hypervisorText";
import LoadError from "../LoadError";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";

const POLL_MS = 2000;
const SLOW_MS = 60 * 1000;

const ConfirmLinkDialog = ({ hostId, hostName, link, onClose }) => {
	const titleId = useId();
	const inputId = useId();
	const errorId = useId();
	const panelRef = useRef(null);
	const queryClient = useQueryClient();
	const toast = useToast();
	const [typed, setTyped] = useState("");
	const { guest, node } = link;
	const mutation = useMutation({
		mutationFn: () => hypervisorAPI.confirm(hostId, guest.id, typed.trim()),
		onSuccess: () => {
			toast.success(`The link of ${hostName} is verified`);
			onClose();
		},
		onSettled: () => {
			invalidateHypervisor(queryClient);
		},
	});
	const close = () => {
		if (!mutation.isPending) onClose();
	};
	useDialogFocus(panelRef, { isOpen: true, onClose: close });
	const error =
		mutation.error &&
		apiErrorText(mutation.error, "Could not confirm the link.");
	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120] p-4">
				<button
					type="button"
					onClick={close}
					className="fixed inset-0 cursor-default"
					tabIndex={-1}
					aria-label="Close"
				/>
				<form
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					onSubmit={(e) => {
						e.preventDefault();
						if (typed.trim() && !mutation.isPending) mutation.mutate();
					}}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-lg w-full relative z-10 max-h-[85vh] flex flex-col"
				>
					<div className="px-4 sm:px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex items-center justify-between gap-3">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
						>
							<ShieldCheck className="h-5 w-5 flex-shrink-0 text-primary-600" />
							Confirm the link by hand
						</h3>
						<button
							type="button"
							onClick={close}
							aria-label="Close dialog"
							className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<div className="px-4 sm:px-6 py-4 flex-1 overflow-y-auto flex flex-col gap-3 text-sm text-secondary-700 dark:text-secondary-200 [overflow-wrap:anywhere]">
						<p>
							Look at {guestTitle(guest)}
							{guest.name && (
								<>
									{" "}
									(<bdi>{guest.name}</bdi>)
								</>
							)}
							{onNode(node)} and make sure it is the machine PatchMon shows as{" "}
							<bdi>{hostName}</bdi>.
						</p>
						<p className="flex items-start gap-2 text-warning-700 dark:text-warning-300">
							<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0" />
							If it is not, PatchMon takes snapshots of the wrong guest, and
							this host has none to go back to.
						</p>
						<div>
							<label
								htmlFor={inputId}
								className="block text-sm font-medium text-secondary-700 dark:text-white mb-1"
							>
								Type the {idLabel(guest)} you see there
							</label>
							<input
								id={inputId}
								type="text"
								autoComplete="off"
								maxLength={128}
								value={typed}
								onChange={(e) => setTyped(e.target.value)}
								aria-invalid={error ? true : undefined}
								aria-describedby={error ? errorId : undefined}
								className="input font-mono min-h-[44px] md:min-h-0"
							/>
							{error && (
								<p
									id={errorId}
									role="alert"
									className="mt-1 text-sm text-danger-600 dark:text-danger-400"
								>
									{error}
								</p>
							)}
						</div>
					</div>
					<div className="px-4 sm:px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex justify-end gap-3">
						<button
							type="button"
							onClick={close}
							disabled={mutation.isPending}
							className="btn-outline min-h-[44px] sm:min-h-0 disabled:opacity-50"
						>
							Cancel
						</button>
						<button
							type="submit"
							disabled={!typed.trim() || mutation.isPending}
							className="btn-primary gap-2 min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{mutation.isPending && (
								<RefreshCw className="h-4 w-4 animate-spin" />
							)}
							They are the same
						</button>
					</div>
				</form>
			</div>
		</ModalPortal>
	);
};

const verifiedText = (link) => {
	const when = link.verified_at ? ` on ${formatDate(link.verified_at)}` : "";
	return link.verified_by === "person"
		? `Someone confirmed this link by hand${when}.`
		: `PatchMon proved that this guest is this host${when}.`;
};

const useSlow = (busy) => {
	const [slow, setSlow] = useState(false);
	useEffect(() => {
		setSlow(false);
		if (!busy) return undefined;
		const timer = setTimeout(() => setSlow(true), SLOW_MS);
		return () => clearTimeout(timer);
	}, [busy]);
	return slow;
};

const VerifyLink = ({ hostId, hostName, link, canManage }) => {
	const queryClient = useQueryClient();
	const [asking, setAsking] = useState(false);
	const [refusal, setRefusal] = useState(null);
	const [confirming, setConfirming] = useState(false);
	const verifying = link.verifying === true;
	const busy = asking || verifying;
	const slow = useSlow(busy);
	const linkQuery = useQuery({
		...hypervisorLinkQuery(hostId),
		enabled: verifying,
		refetchInterval: POLL_MS,
	});

	const wasVerifying = useRef(verifying);
	useEffect(() => {
		if (wasVerifying.current && !verifying) invalidateHypervisor(queryClient);
		wasVerifying.current = verifying;
	}, [verifying, queryClient]);

	const reason = (code, describe = verifyReason) => {
		const { text, fix } = describe(code, {
			host: hostName,
			node: link.node?.name,
			platform: link.node?.platform,
			label: link.guest?.id_label,
			id: link.guest?.external_id,
			canConfirm: link.can_confirm,
		});
		return [text, fix].filter(Boolean).join(" ");
	};

	const verify = async () => {
		setAsking(true);
		setRefusal(null);
		try {
			await hypervisorAPI.verify(hostId);
			queryClient.setQueryData(
				hypervisorKeys.link(hostId),
				(old) => old && { ...old, verifying: true, problem_code: null },
			);
		} catch (err) {
			const code = err?.response?.data?.code;
			setRefusal(
				isVerifyReason(code)
					? reason(code)
					: apiErrorText(err, "Could not verify the link."),
			);
		} finally {
			setAsking(false);
		}
	};

	if (link.trust === "verified") {
		return (
			<p className="flex items-start gap-2 text-sm text-secondary-700 dark:text-secondary-200">
				<BadgeCheck className="h-4 w-4 mt-0.5 flex-shrink-0 text-success-600 dark:text-success-400" />
				<span>
					<span className="font-medium text-success-700 dark:text-success-300">
						Verified.
					</span>{" "}
					{verifiedText(link)}
				</span>
			</p>
		);
	}

	const problem =
		refusal ??
		(link.problem_code ? reason(link.problem_code, verifyEndedReason) : null);

	return (
		<div className="flex flex-col gap-2">
			<p className="text-sm text-secondary-700 dark:text-secondary-200">
				Not verified. PatchMon takes snapshots only when it is certain that this
				guest is this host.
			</p>
			<div aria-live="polite">
				{!busy && problem && (
					<p className="text-sm text-danger-700 dark:text-danger-300 [overflow-wrap:anywhere]">
						{problem}
					</p>
				)}
				{busy && (
					<p className="flex items-center gap-2 text-sm text-secondary-700 dark:text-secondary-200">
						<RefreshCw className="h-4 w-4 animate-spin" />
						{slow
							? "No answer yet. PatchMon is still checking."
							: "Checking. This can take up to a minute."}
					</p>
				)}
			</div>
			{busy && <LoadError query={linkQuery} what="the answer" compact />}
			{canManage ? (
				<div className="flex flex-wrap gap-2">
					{link.can_verify && (
						<button
							type="button"
							onClick={verify}
							disabled={busy}
							className="btn-primary gap-2 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							<ShieldCheck className="h-4 w-4" />
							{problem ? "Verify again" : "Verify"}
						</button>
					)}
					{link.can_confirm && (problem || !link.can_verify) && (
						<button
							type="button"
							onClick={() => setConfirming(true)}
							disabled={busy}
							className="btn-outline min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							Confirm by hand
						</button>
					)}
				</div>
			) : (
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					Someone who can manage hosts can verify it.
				</p>
			)}
			{canManage && !link.can_verify && !link.can_confirm && (
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					This link cannot be verified, because neither the UUID nor a MAC
					address matches. Choose another guest if this is the wrong one.
				</p>
			)}
			{confirming && (
				<ConfirmLinkDialog
					hostId={hostId}
					hostName={hostName}
					link={link}
					onClose={() => setConfirming(false)}
				/>
			)}
		</div>
	);
};

export default VerifyLink;
