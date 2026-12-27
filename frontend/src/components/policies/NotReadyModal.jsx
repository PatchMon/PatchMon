import {
	AlertTriangle,
	CheckCircle2,
	CheckSquare,
	RefreshCw,
	Square,
	X,
} from "lucide-react";
import { useId, useRef, useState } from "react";
import { useAuthOptional } from "../../contexts/AuthContext";
import { hypervisorAPI, isHostsNotReady } from "../../utils/hypervisorApi";
import {
	hostsCount,
	notReadySentences,
	outcomeCounts,
	PATCHED_WITHOUT,
} from "../../utils/hypervisorText";
import { refusalMessage } from "../../utils/policiesApi";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";
import NotReadyList from "./NotReadyList";

const CheckButton = ({ checked, onClick, disabled, children, label }) => (
	<button
		type="button"
		aria-pressed={checked}
		aria-label={label}
		disabled={disabled}
		onClick={onClick}
		className="inline-flex w-fit items-center gap-2 rounded min-h-[44px] md:min-h-[28px] text-left text-sm text-secondary-900 dark:text-white focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 disabled:opacity-50 disabled:cursor-not-allowed"
	>
		{checked ? (
			<CheckSquare className="h-4 w-4 flex-shrink-0 text-primary-600 dark:text-primary-400" />
		) : (
			<Square className="h-4 w-4 flex-shrink-0 text-secondary-400" />
		)}
		{children}
	</button>
);

const NotReadyModal = ({
	report,
	verb = "Save",
	changed = false,
	newIds,
	busy = false,
	checking = false,
	error,
	onRecheck,
	onConfirm,
	onClose,
}) => {
	const titleId = useId();
	const introId = useId();
	const panelRef = useRef(null);
	const cancelRef = useRef(null);
	const [ticked, setTicked] = useState(() => new Set());
	const close = () => {
		if (!busy) onClose();
	};
	useDialogFocus(panelRef, {
		isOpen: true,
		onClose: close,
		initialFocusRef: cancelRef,
	});

	const hosts = report.hosts ?? [];
	const total = report.total ?? hosts.length;
	const choosable = hosts.filter((h) => h.outcome !== PATCHED_WITHOUT);
	const chosen = new Set(
		choosable.filter((h) => ticked.has(h.host_id)).map((h) => h.host_id),
	);
	const counts = outcomeCounts(report, chosen);
	const sentences = notReadySentences(counts);
	const allTicked = choosable.length > 0 && chosen.size === choosable.length;
	const locked = busy || checking;

	const toggle = (hostId) =>
		setTicked((prev) => {
			const next = new Set(prev);
			if (next.has(hostId)) next.delete(hostId);
			else next.add(hostId);
			return next;
		});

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
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					aria-describedby={introId}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-2xl w-full relative z-10 max-h-[90vh] flex flex-col"
				>
					<div className="px-4 sm:px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex items-center justify-between gap-3">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
						>
							{total === 0 ? (
								<CheckCircle2 className="h-5 w-5 flex-shrink-0 text-success-600 dark:text-success-400" />
							) : (
								<AlertTriangle className="h-5 w-5 flex-shrink-0 text-warning-600 dark:text-warning-400" />
							)}
							{total === 0
								? "Every host is ready for a snapshot"
								: `${hostsCount(total)} ${total === 1 ? "is" : "are"} not ready for a snapshot`}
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
					<div className="px-4 sm:px-6 py-4 flex-1 min-h-0 overflow-y-auto flex flex-col gap-3">
						<p
							id={introId}
							className="text-sm text-secondary-700 dark:text-secondary-200"
						>
							{total === 0
								? "Nothing has changed yet."
								: `Nothing has changed yet. This policy takes a snapshot before patching, and PatchMon cannot take one here. Fix these hosts and check again, or ${choosable.length > 0 ? "decide below what happens to them" : "go on without a snapshot"}.`}
						</p>
						{changed && total > 0 && (
							<p
								role="alert"
								className="flex items-start gap-2 rounded-md border border-warning-300 dark:border-warning-600 bg-warning-50 dark:bg-warning-900/20 p-3 text-sm text-warning-800 dark:text-warning-200"
							>
								<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0" />
								The list has changed since you last saw it. Look through it
								again before you go on.
							</p>
						)}
						{choosable.length > 1 && (
							<CheckButton
								checked={allTicked}
								disabled={locked}
								onClick={() =>
									setTicked(
										allTicked
											? new Set()
											: new Set(choosable.map((h) => h.host_id)),
									)
								}
							>
								Patch all {choosable.length} listed hosts without a snapshot
							</CheckButton>
						)}
						{hosts.length > 0 && (
							<NotReadyList
								hosts={hosts}
								newIds={newIds}
								renderChoice={(entry) =>
									entry.outcome === PATCHED_WITHOUT ? null : (
										<CheckButton
											checked={chosen.has(entry.host_id)}
											disabled={locked}
											onClick={() => toggle(entry.host_id)}
											label={`Patch ${entry.host_name || "this host"} without a snapshot`}
										>
											Patch this host without a snapshot
										</CheckButton>
									)
								}
							/>
						)}
						{total > hosts.length && hosts.length > 0 && (
							<p className="text-sm text-secondary-600 dark:text-secondary-300">
								And {hostsCount(total - hosts.length)} more, not listed here.
							</p>
						)}
					</div>
					<div className="px-4 sm:px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex-shrink-0 flex flex-col gap-3">
						<div aria-live="polite" className="text-sm">
							{sentences.length > 0 && (
								<>
									<p className="font-medium text-secondary-900 dark:text-white">
										If you go on:
									</p>
									<ul className="text-secondary-700 dark:text-secondary-200">
										{sentences.map((s) => (
											<li key={s}>{s}</li>
										))}
									</ul>
									{chosen.size > 0 && (
										<p className="mt-1 text-xs text-secondary-600 dark:text-secondary-300">
											Hosts you ticked get a host override that turns the
											snapshot off. You can remove it later under Host
											overrides.
										</p>
									)}
								</>
							)}
						</div>
						{error && (
							<p
								role="alert"
								className="text-sm text-danger-700 dark:text-danger-300 [overflow-wrap:anywhere]"
							>
								{error}
							</p>
						)}
						<div className="flex flex-col-reverse sm:flex-row sm:justify-end gap-3">
							<button
								ref={cancelRef}
								type="button"
								onClick={close}
								disabled={busy}
								className="btn-outline min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
							>
								Cancel
							</button>
							{onRecheck && (
								<button
									type="button"
									onClick={onRecheck}
									disabled={locked}
									className="btn-outline gap-2 min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									<RefreshCw
										className={`h-4 w-4 ${checking ? "animate-spin" : ""}`}
									/>
									Check again
								</button>
							)}
							<button
								type="button"
								onClick={() => onConfirm([...chosen])}
								disabled={locked}
								className="btn-primary gap-2 min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
							>
								{busy && <RefreshCw className="h-4 w-4 animate-spin" />}
								{total === 0
									? verb
									: counts.without === 0
										? `${verb}, do not patch ${total === 1 ? "it" : "them"} yet`
										: counts.waiting === 0
											? `${verb}, patch without a snapshot`
											: `${verb} with these choices`}
							</button>
						</div>
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

const idsOf = (report) => new Set((report?.hosts ?? []).map((h) => h.host_id));

const addedIds = (before, after) => {
	const known = idsOf(before);
	return new Set([...idsOf(after)].filter((hostId) => !known.has(hostId)));
};

export const useNotReadyGate = () => {
	const canViewHosts = useAuthOptional()?.canViewHosts?.() === true;
	const [state, setState] = useState(null);
	const patch = (changes) => setState((s) => (s ? { ...s, ...changes } : s));

	const open = (err, { verb, send, recheck, fallback }) => {
		if (!isHostsNotReady(err)) return false;
		setState({ report: err.response.data, verb, send, recheck, fallback });
		return true;
	};

	const onConfirm = async (without) => {
		patch({ busy: true, error: null });
		const { report, send, fallback } = state;
		try {
			await send(
				report.total === 0
					? {}
					: {
							acknowledge: report.check,
							...(without.length > 0 ? { without_snapshot: without } : {}),
						},
				outcomeCounts(report, new Set(without)),
			);
			setState(null);
		} catch (err) {
			if (isHostsNotReady(err)) {
				patch({
					busy: false,
					changed: true,
					newIds: addedIds(report, err.response.data),
					report: err.response.data,
				});
			} else {
				patch({ busy: false, error: refusalMessage(err, fallback) });
			}
		}
	};

	const onRecheck = async () => {
		patch({ checking: true, error: null });
		try {
			const report = await hypervisorAPI.readiness(state.recheck(state.report));
			const added = addedIds(state.report, report);
			patch({
				checking: false,
				report,
				newIds: added,
				changed: added.size > 0,
			});
		} catch (err) {
			patch({
				checking: false,
				error: refusalMessage(err, "Could not check the hosts again"),
			});
		}
	};

	const modal = state ? (
		<NotReadyModal
			report={state.report}
			verb={state.verb}
			changed={state.changed}
			newIds={state.newIds}
			busy={state.busy}
			checking={state.checking}
			error={state.error}
			onRecheck={state.recheck && canViewHosts ? onRecheck : undefined}
			onConfirm={onConfirm}
			onClose={() => setState(null)}
		/>
	) : null;

	return { open, modal };
};

export default NotReadyModal;
