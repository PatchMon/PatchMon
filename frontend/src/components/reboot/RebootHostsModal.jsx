import { useMutation, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, Info, Power, RefreshCw, X } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { useToast } from "../../contexts/ToastContext";
import { toLocalInputValue } from "../../utils/localDateTime";
import { timeInBothZones } from "../../utils/plannedTime";
import { proxmoxRebootWarning } from "../../utils/proxmox";
import {
	clampSeconds,
	MAX_REBOOT_REASON_LENGTH,
	MAX_REBOOT_SCHEDULE_DAYS,
	MAX_REBOOT_SECONDS,
	REBOOT_DELAY_OPTIONS,
	REBOOT_REASON_SHORT,
	rebootAPI,
	rebootAvailability,
	rebootErrorMessage,
	rebootRefusal,
} from "../../utils/rebootApi";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";

const hostLabel = (host) =>
	host?.friendly_name || host?.hostname || host?.id || "Unknown host";

const pluralHosts = (n) => `${n} ${n === 1 ? "host" : "hosts"}`;

const DAY_MS = 24 * 60 * 60 * 1000;

export const scheduledAtError = (value, now = Date.now()) => {
	if (!value) return "Choose a date and time.";
	const t = new Date(value).getTime();
	if (!Number.isFinite(t)) return "Choose a valid date and time.";
	if (t < now + 60 * 1000) return "Choose a time at least a minute from now.";
	if (t > now + MAX_REBOOT_SCHEDULE_DAYS * DAY_MS) {
		return `Choose a time within ${MAX_REBOOT_SCHEDULE_DAYS} days.`;
	}
	return null;
};

const inputClass =
	"w-full px-3 py-2 border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-800 text-secondary-900 dark:text-white text-sm focus:ring-2 focus:ring-primary-500 focus:border-primary-500 min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed";

const UnavailablePanel = ({ state }) => (
	<div
		role="alert"
		className="p-3 bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md space-y-1"
	>
		<p className="text-sm font-medium text-danger-800 dark:text-danger-200">
			{state.message}
		</p>
		{state.fix && (
			<p className="text-sm text-danger-700 dark:text-danger-300">
				<span className="font-medium">How to fix: </span>
				{state.fix}
			</p>
		)}
	</div>
);

const WhenChoice = ({
	id,
	name,
	value,
	current,
	disabled,
	onChange,
	label,
}) => (
	<label
		htmlFor={id}
		className={`flex items-center gap-2 text-sm min-h-[44px] sm:min-h-0 ${disabled ? "opacity-50 cursor-not-allowed" : "cursor-pointer"} text-secondary-800 dark:text-secondary-100`}
	>
		<input
			id={id}
			type="radio"
			name={name}
			value={value}
			checked={current === value}
			disabled={disabled}
			onChange={() => onChange(value)}
			className="h-4 w-4 text-primary-600 focus:ring-primary-500"
		/>
		{label}
	</label>
);

const RebootHostsModal = ({
	isOpen,
	onClose,
	hosts = [],
	onDone,
	canReboot,
	connected,
}) => {
	const titleId = useId();
	const whenName = useId();
	const delayId = useId();
	const scheduleId = useId();
	const staggerId = useId();
	const reasonId = useId();
	const panelRef = useRef(null);
	const cancelRef = useRef(null);
	const queryClient = useQueryClient();
	const toast = useToast();
	const [when, setWhen] = useState(null);
	const [delaySeconds, setDelaySeconds] = useState(60);
	const [bulkDelay, setBulkDelay] = useState(0);
	const [bulkScheduled, setBulkScheduled] = useState(false);
	const [scheduledLocal, setScheduledLocal] = useState("");
	const [staggerSeconds, setStaggerSeconds] = useState(0);
	const [reason, setReason] = useState("");
	const [error, setError] = useState(null);
	const [refused, setRefused] = useState(null);
	const [skippedRows, setSkippedRows] = useState(null);

	const isBulk = hosts.length > 1;
	const single = isBulk ? null : hosts[0];
	const singleState = single
		? refused || rebootAvailability(single, { canReboot, connected })
		: null;

	const assessed = hosts.map((h) => ({
		host: h,
		state: rebootAvailability(h, { canReboot }),
	}));
	const eligible = (a) =>
		bulkScheduled ? a.state.schedulable : a.state.available;
	const bulkTargets = assessed.filter(eligible);
	const bulkBlocked = assessed.filter((a) => !eligible(a));
	const anySchedulable = assessed.some((a) => a.state.schedulable);
	const blockedByReason = bulkBlocked.reduce((acc, a) => {
		const key = a.state.reason || "unknown";
		acc[key] = (acc[key] || 0) + 1;
		return acc;
	}, {});
	const hostById = new Map(hosts.map((h) => [h.id, h]));

	const onlySchedule =
		!isBulk && singleState && !singleState.available && singleState.schedulable;
	useEffect(() => {
		if (onlySchedule && when !== "scheduled") setWhen("scheduled");
	}, [onlySchedule, when]);
	const effectiveWhen = onlySchedule ? "scheduled" : when || "now";

	const close = () => {
		setError(null);
		setRefused(null);
		setSkippedRows(null);
		setWhen(null);
		setDelaySeconds(60);
		setBulkDelay(0);
		setBulkScheduled(false);
		setScheduledLocal("");
		setStaggerSeconds(0);
		setReason("");
		onClose?.();
	};

	useDialogFocus(panelRef, {
		isOpen,
		onClose: close,
		initialFocusRef: cancelRef,
	});

	const invalidate = (hostIds) => {
		for (const id of hostIds) {
			queryClient.invalidateQueries({ queryKey: ["host", id] });
			queryClient.invalidateQueries({ queryKey: ["host-activity", id] });
			queryClient.invalidateQueries({ queryKey: ["host-reboots", id] });
			queryClient.invalidateQueries({ queryKey: ["patching-runs", id] });
		}
		queryClient.invalidateQueries({ queryKey: ["hosts"] });
	};

	const singleRequest = () => {
		if (effectiveWhen === "scheduled") {
			return {
				scheduled_at: new Date(scheduledLocal).toISOString(),
				reason,
			};
		}
		return {
			delay_seconds: effectiveWhen === "delay" ? delaySeconds : 0,
			reason,
		};
	};

	const mutation = useMutation({
		mutationFn: () =>
			isBulk
				? rebootAPI.bulkReboot(
						bulkTargets.map((a) => a.host.id),
						{
							delay_seconds: bulkScheduled ? 0 : bulkDelay,
							stagger_seconds: staggerSeconds,
							reason,
							...(bulkScheduled
								? { scheduled_at: new Date(scheduledLocal).toISOString() }
								: {}),
						},
					)
				: rebootAPI.rebootHost(single.id, singleRequest()).then((data) => ({
						created: [{ host_id: single.id, reboot_id: data?.reboot?.id }],
						skipped: [],
					})),
		onSuccess: (result) => {
			invalidate(hosts.map((h) => h.id));
			const created = result.created.length;
			if (created > 0) {
				toast.success(
					isBulk
						? `Reboot ${bulkScheduled ? "scheduled" : "requested"} for ${pluralHosts(created)}`
						: effectiveWhen === "scheduled"
							? `Reboot scheduled for ${hostLabel(single)}`
							: `Reboot requested for ${hostLabel(single)}`,
				);
			}
			const skipped = [
				...bulkBlocked.map((a) => ({
					host_id: a.host.id,
					reason: a.state.message,
					reboot_unavailable_fix: a.state.fix || undefined,
				})),
				...result.skipped,
			];
			onDone?.({ created: result.created, skipped });
			if (isBulk && skipped.length > 0) {
				if (created === 0) {
					toast.error(`No hosts were rebooted (${skipped.length} skipped)`);
				} else {
					toast.warning(`${pluralHosts(skipped.length)} skipped`);
				}
				setSkippedRows(skipped);
				return;
			}
			close();
		},
		onError: (err) => {
			const refusal = isBulk ? null : rebootRefusal(err, single);
			if (refusal) {
				setRefused(refusal);
				return;
			}
			setError(rebootErrorMessage(err));
		},
	});

	if (!isOpen || hosts.length === 0) return null;

	const showSummary = Array.isArray(skippedRows) && skippedRows.length > 0;
	const title = isBulk
		? `Reboot ${pluralHosts(hosts.length)}`
		: `Reboot ${hostLabel(single)}`;
	const singleBlocked =
		!isBulk && !singleState.available && !singleState.schedulable;
	const scheduledMode = isBulk ? bulkScheduled : effectiveWhen === "scheduled";
	const scheduleProblem = scheduledMode
		? scheduledAtError(scheduledLocal)
		: null;
	const noAction = isBulk
		? bulkTargets.length === 0 && !anySchedulable
		: singleBlocked;
	const canSubmit =
		!noAction && !scheduleProblem && (!isBulk || bulkTargets.length > 0);
	const confirmLabel = isBulk
		? bulkScheduled
			? `Schedule ${pluralHosts(bulkTargets.length)}`
			: bulkTargets.length > 0
				? `Reboot ${pluralHosts(bulkTargets.length)}`
				: "Reboot"
		: effectiveWhen === "scheduled"
			? "Schedule reboot"
			: effectiveWhen === "delay"
				? "Reboot after delay"
				: "Reboot now";
	const guestWarning = proxmoxRebootWarning(
		(isBulk ? bulkTargets.map((a) => a.host) : [single]).map((h) => h.os_type),
	);
	const now = new Date();
	const minLocal = toLocalInputValue(
		new Date(Math.ceil((now.getTime() + 60 * 1000) / 60000) * 60000),
	);
	const maxLocal = toLocalInputValue(
		new Date(now.getTime() + MAX_REBOOT_SCHEDULE_DAYS * DAY_MS),
	);

	const scheduledText =
		scheduledLocal && !scheduleProblem ? timeInBothZones(scheduledLocal) : null;

	const scheduleField = (className) => (
		<div className={className}>
			<label htmlFor={scheduleId} className="sr-only">
				Scheduled time
			</label>
			<input
				id={scheduleId}
				type="datetime-local"
				value={scheduledLocal}
				min={minLocal}
				max={maxLocal}
				onChange={(e) => setScheduledLocal(e.target.value)}
				className={inputClass}
			/>
			<p className="text-xs text-secondary-500 dark:text-secondary-400">
				Your local time. Up to {MAX_REBOOT_SCHEDULE_DAYS} days ahead.
			</p>
			{scheduledText && (
				<p className="text-xs text-secondary-700 dark:text-secondary-200">
					Reboot at {scheduledText}.
				</p>
			)}
			{scheduledLocal && scheduleProblem && (
				<p className="text-xs text-danger-600 dark:text-danger-400">
					{scheduleProblem}
				</p>
			)}
		</div>
	);

	const reasonField = (
		<div>
			<label htmlFor={reasonId} className="label mb-1">
				Reason (optional)
			</label>
			<textarea
				id={reasonId}
				rows={2}
				maxLength={MAX_REBOOT_REASON_LENGTH}
				value={reason}
				onChange={(e) => setReason(e.target.value)}
				placeholder="Shown in Agent Activity"
				className={`${inputClass} resize-y`}
			/>
			<p className="mt-1 text-xs text-secondary-500 dark:text-secondary-400 text-right">
				{reason.length}/{MAX_REBOOT_REASON_LENGTH}
			</p>
		</div>
	);

	const renderSingle = () => {
		if (singleBlocked) {
			return (
				<>
					<p className="text-sm text-secondary-700 dark:text-secondary-300">
						PatchMon cannot reboot this host.
					</p>
					<UnavailablePanel state={singleState} />
				</>
			);
		}
		return (
			<>
				<p className="text-sm text-secondary-700 dark:text-secondary-300">
					The host will reboot and be unavailable until it boots again.
				</p>
				<div className="p-3 bg-warning-50 dark:bg-warning-900/30 border border-warning-200 dark:border-warning-700 rounded-md flex gap-2">
					<AlertTriangle className="h-4 w-4 text-warning-600 dark:text-warning-400 flex-shrink-0 mt-0.5" />
					<p className="text-sm text-warning-800 dark:text-warning-200">
						Running services and user sessions will be interrupted.
						{guestWarning && <> {guestWarning}</>}
					</p>
				</div>
				{onlySchedule && (
					<div className="p-3 bg-secondary-50 dark:bg-secondary-700 border border-secondary-200 dark:border-secondary-600 rounded-md flex gap-2">
						<Info className="h-4 w-4 text-secondary-500 dark:text-secondary-300 flex-shrink-0 mt-0.5" />
						<p className="text-sm text-secondary-700 dark:text-secondary-200">
							{singleState.message} {singleState.fix}
						</p>
					</div>
				)}
				<fieldset className="space-y-1">
					<legend className="label mb-1">When</legend>
					<WhenChoice
						id={`${whenName}-now`}
						name={whenName}
						value="now"
						current={effectiveWhen}
						disabled={onlySchedule}
						onChange={setWhen}
						label="Now"
					/>
					<WhenChoice
						id={`${whenName}-delay`}
						name={whenName}
						value="delay"
						current={effectiveWhen}
						disabled={onlySchedule}
						onChange={setWhen}
						label="After a delay"
					/>
					{effectiveWhen === "delay" && (
						<div className="pl-6">
							<label htmlFor={delayId} className="sr-only">
								Delay
							</label>
							<select
								id={delayId}
								value={delaySeconds}
								onChange={(e) => setDelaySeconds(clampSeconds(e.target.value))}
								className={inputClass}
							>
								{REBOOT_DELAY_OPTIONS.filter((o) => o.value > 0).map((o) => (
									<option key={o.value} value={o.value}>
										{o.label}
									</option>
								))}
							</select>
						</div>
					)}
					<WhenChoice
						id={`${whenName}-scheduled`}
						name={whenName}
						value="scheduled"
						current={effectiveWhen}
						onChange={setWhen}
						label="At a scheduled time"
					/>
					{effectiveWhen === "scheduled" && scheduleField("pl-6 space-y-1")}
				</fieldset>
				{reasonField}
			</>
		);
	};

	const renderBulk = () => (
		<>
			<p className="text-sm text-secondary-700 dark:text-secondary-300">
				Each selected host will reboot. Hosts with a reboot or patch run already
				in progress are skipped.
			</p>
			<div className="p-3 bg-warning-50 dark:bg-warning-900/30 border border-warning-200 dark:border-warning-700 rounded-md flex gap-2">
				<AlertTriangle className="h-4 w-4 text-warning-600 dark:text-warning-400 flex-shrink-0 mt-0.5" />
				<p className="text-sm text-warning-800 dark:text-warning-200">
					Running services and user sessions will be interrupted.
					{guestWarning && <> {guestWarning}</>}
				</p>
			</div>
			{bulkBlocked.length > 0 && (
				<div className="text-xs text-secondary-600 dark:text-secondary-300">
					<p className="font-medium">
						{pluralHosts(bulkBlocked.length)} will be skipped:
					</p>
					<ul className="list-disc pl-5">
						{Object.entries(blockedByReason).map(([key, count]) => (
							<li key={key}>
								{pluralHosts(count)}: {REBOOT_REASON_SHORT[key] || key}
							</li>
						))}
					</ul>
					<p className="mt-1">
						{!bulkScheduled && bulkBlocked.some((a) => a.state.schedulable)
							? "Offline hosts can be included by choosing At a scheduled time. "
							: ""}
						Open a single host's reboot dialog to see how to fix the rest.
					</p>
				</div>
			)}
			{!noAction && (
				<>
					<div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
						<div>
							<label htmlFor={delayId} className="label mb-1">
								When
							</label>
							<select
								id={delayId}
								value={bulkScheduled ? "scheduled" : String(bulkDelay)}
								onChange={(e) => {
									if (e.target.value === "scheduled") {
										setBulkScheduled(true);
										return;
									}
									setBulkScheduled(false);
									setBulkDelay(clampSeconds(e.target.value));
								}}
								className={inputClass}
							>
								{REBOOT_DELAY_OPTIONS.map((o) => (
									<option key={o.value} value={String(o.value)}>
										{o.label}
									</option>
								))}
								<option value="scheduled">At a scheduled time</option>
							</select>
						</div>
						<div>
							<label htmlFor={staggerId} className="label mb-1">
								Seconds between hosts
							</label>
							<input
								id={staggerId}
								type="number"
								min={0}
								max={MAX_REBOOT_SECONDS}
								value={staggerSeconds}
								onChange={(e) =>
									setStaggerSeconds(clampSeconds(e.target.value))
								}
								className={inputClass}
							/>
						</div>
					</div>
					{bulkScheduled && scheduleField("space-y-1")}
					{reasonField}
				</>
			)}
		</>
	);

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black/50 flex items-center justify-center z-[120] p-4">
				<button
					type="button"
					onClick={close}
					className="fixed inset-0 cursor-default"
					aria-label="Close"
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby={titleId}
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-md w-full relative z-10 max-h-[85vh] flex flex-col"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex-shrink-0">
						<div className="flex items-center justify-between gap-3">
							<h3
								id={titleId}
								className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2 min-w-0"
							>
								<Power className="h-5 w-5 text-warning-600 flex-shrink-0" />
								<span className="truncate">
									{showSummary ? "Some hosts were skipped" : title}
								</span>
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
					</div>

					<div className="px-6 py-4 space-y-4 flex-1 overflow-y-auto">
						{showSummary ? (
							<ul className="space-y-2" aria-label="Skipped hosts">
								{skippedRows.map((row) => (
									<li
										key={row.host_id}
										className="text-sm border border-secondary-200 dark:border-secondary-600 rounded-md px-3 py-2"
									>
										<p className="font-medium text-secondary-900 dark:text-white">
											{hostLabel(
												hostById.get(row.host_id) || { id: row.host_id },
											)}
										</p>
										<p className="text-secondary-600 dark:text-secondary-300">
											{row.reason || "Skipped"}
										</p>
										{row.reboot_unavailable_fix && (
											<p className="mt-1 text-xs text-secondary-500 dark:text-secondary-400">
												<span className="font-medium">How to fix: </span>
												{row.reboot_unavailable_fix}
											</p>
										)}
									</li>
								))}
							</ul>
						) : (
							<>
								{isBulk ? renderBulk() : renderSingle()}
								{error && (
									<div
										role="alert"
										className="p-3 bg-danger-50 dark:bg-danger-900 border border-danger-200 dark:border-danger-700 rounded-md"
									>
										<p className="text-sm text-danger-700 dark:text-danger-300">
											{error}
										</p>
									</div>
								)}
							</>
						)}
					</div>

					<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex justify-end gap-3 flex-shrink-0">
						{showSummary || noAction ? (
							<button
								ref={cancelRef}
								type="button"
								onClick={close}
								className={`${showSummary ? "btn-primary" : "btn-outline"} min-h-[44px] sm:min-h-0`}
							>
								{showSummary ? "Done" : "Close"}
							</button>
						) : (
							<>
								<button
									ref={cancelRef}
									type="button"
									onClick={close}
									className="btn-outline min-h-[44px] sm:min-h-0"
								>
									Cancel
								</button>
								<button
									type="button"
									onClick={() => {
										setError(null);
										mutation.mutate();
									}}
									disabled={mutation.isPending || !canSubmit}
									className="btn-danger gap-2 min-h-[44px] sm:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
								>
									{mutation.isPending && (
										<RefreshCw className="h-4 w-4 animate-spin" />
									)}
									{confirmLabel}
								</button>
							</>
						)}
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default RebootHostsModal;
