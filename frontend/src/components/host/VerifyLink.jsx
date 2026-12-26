import { useMutation, useQueryClient } from "@tanstack/react-query";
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
	invalidateHypervisor,
} from "../../utils/hypervisorApi";
import {
	apiErrorText,
	guestTitle,
	idLabel,
	onNode,
	reasonInfo,
} from "../../utils/hypervisorText";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";

const POLL_MS = 2000;
const POLL_LIMIT_MS = 60 * 1000;

const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

export const pollVerification = async (hostId, isActive, onLink) => {
	const deadline = Date.now() + POLL_LIMIT_MS;
	while (isActive() && Date.now() < deadline) {
		await wait(POLL_MS);
		if (!isActive()) return "stopped";
		let link;
		try {
			link = await hypervisorAPI.getLink(hostId);
		} catch {
			continue;
		}
		if (!isActive()) return "stopped";
		onLink(link);
		if (link.trust === "verified") return "verified";
		if (link.state !== "linked") return "unlinked";
		if (link.problem_code && link.verifying !== true) return "failed";
	}
	return "timeout";
};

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

const VerifyLink = ({ hostId, hostName, link, canManage }) => {
	const queryClient = useQueryClient();
	const [checking, setChecking] = useState(false);
	const [result, setResult] = useState(null);
	const [confirming, setConfirming] = useState(false);
	const active = useRef(true);
	useEffect(() => {
		active.current = true;
		return () => {
			active.current = false;
		};
	}, []);

	const verify = async () => {
		setChecking(true);
		setResult(null);
		try {
			await hypervisorAPI.verify(hostId);
			const outcome = await pollVerification(
				hostId,
				() => active.current,
				(next) => queryClient.setQueryData(hypervisorKeys.link(hostId), next),
			);
			if (!active.current) return;
			setResult(
				outcome === "timeout"
					? "PatchMon got no answer within a minute. Try again."
					: null,
			);
			invalidateHypervisor(queryClient);
		} catch (err) {
			if (active.current) {
				setResult(apiErrorText(err, "Could not verify the link."));
			}
		} finally {
			if (active.current) setChecking(false);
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

	const busy = checking || link.verifying === true;
	const failure = link.problem_code
		? reasonInfo(link.problem_code, {
				host: hostName,
				node: link.node?.name,
				platform: link.node?.platform,
				label: link.guest?.id_label,
				id: link.guest?.external_id,
				canConfirm: link.can_confirm,
			})
		: null;

	return (
		<div className="flex flex-col gap-2">
			<p className="text-sm text-secondary-700 dark:text-secondary-200">
				Not verified. PatchMon takes snapshots only when it is certain that this
				guest is this host.
			</p>
			<div aria-live="polite">
				{!busy && (failure || result) && (
					<p className="text-sm text-danger-700 dark:text-danger-300 [overflow-wrap:anywhere]">
						{failure
							? [failure.text, failure.fix].filter(Boolean).join(" ")
							: result}
					</p>
				)}
				{busy && (
					<p className="flex items-center gap-2 text-sm text-secondary-700 dark:text-secondary-200">
						<RefreshCw className="h-4 w-4 animate-spin" />
						Checking. This can take up to a minute.
					</p>
				)}
			</div>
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
							{failure || result ? "Verify again" : "Verify"}
						</button>
					)}
					{link.can_confirm && (failure || result || !link.can_verify) && (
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
