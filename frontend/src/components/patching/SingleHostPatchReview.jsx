import { useQuery } from "@tanstack/react-query";
import {
	CheckCircle2,
	Info,
	ListChecks,
	RefreshCw,
	Wrench,
	X,
} from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import {
	snapshotRefusalText,
	snapshotWarningText,
} from "../../utils/hypervisorText";
import {
	FOUR_EYES_APPROVAL_REQUIRED,
	patchingAPI,
} from "../../utils/patchingApi";
import {
	defaultRestart,
	ONLY_APPROVER_NOTE,
	onlyApprover,
	RESTART_CHOICES,
	restartLock,
	reviewResult,
	reviewSentences,
	reviewUnsupportedOs,
	scheduleDelayed,
	submitLabel,
	timingProblem,
	waitsForApproval,
} from "../../utils/patchReview";
import { formatPlannedTime } from "../../utils/plannedTime";
import { isProxmoxVE, PROXMOX_VE_REBOOT_WARNING } from "../../utils/proxmox";
import { TIMING_REFRESH_MS } from "../../utils/startTiming";
import ModalPortal from "../ui/ModalPortal";
import { useDialogFocus } from "../ui/useDialogFocus";
import { PatchAnywayRow } from "./FailedDryRunNotice";
import RemovedPackagesNotice from "./RemovedPackagesNotice";

const RadioRow = ({ name, value, checked, onChange, disabled, children }) => (
	<label
		className={`flex items-start gap-3 rounded-md border px-3 py-2.5 min-h-[44px] ${
			checked
				? "border-primary-500 bg-primary-50 dark:bg-primary-900/30 dark:border-primary-400"
				: "border-secondary-200 dark:border-secondary-600"
		} ${disabled ? "opacity-60 cursor-not-allowed" : "cursor-pointer"}`}
	>
		<input
			type="radio"
			name={name}
			value={value}
			checked={checked}
			disabled={disabled}
			onChange={() => onChange(value)}
			className="mt-0.5 h-4 w-4 text-primary-600 focus:ring-primary-500"
		/>
		<span className="text-sm text-secondary-900 dark:text-white">
			{children}
		</span>
	</label>
);

const Section = ({ title, children }) => (
	<fieldset className="space-y-2">
		<legend className="text-sm font-medium text-secondary-900 dark:text-white mb-2">
			{title}
		</legend>
		{children}
	</fieldset>
);

const REPLACED_REASON =
	"Replaced by a new request with a different reboot setting";
const LEFTOVER_DRY_RUN_WARNING =
	"The earlier dry run could not be withdrawn. It may still be waiting for approval, or may already have been approved. Check Runs & History before approving anything else, so that the host is not patched twice.";

const notPassedText = ({ status, earlier, error }) =>
	status === "failed" && !earlier
		? `The last dry run on this host did not pass: ${error}`
		: error;

const dryRunPassedText = ({ packages_affected: affected }) => {
	const n = affected?.length || 0;
	return n === 0
		? "The dry run passed."
		: `The dry run passed: ${n} ${n === 1 ? "package" : "packages"} will be updated, dependencies included.`;
};

const SingleHostPatchReview = ({
	onClose,
	onSuccess,
	patchType = "patch_package",
	packageNames,
	presetHosts,
	notice,
	draft,
	onUseWizard,
	onUnsupportedOs,
}) => {
	const host = presetHosts[0];
	const hostName = host.friendly_name || host.hostname || host.id;
	const panelRef = useRef(null);
	const titleId = useId();
	const navigate = useNavigate();
	const [when, setWhen] = useState(draft?.when ?? "window");
	const [restartChoice, setRestart] = useState(draft?.restart ?? null);
	const [askApproval, setAskApproval] = useState(Boolean(draft?.askApproval));
	const [patchAnyway, setPatchAnyway] = useState(
		Boolean(draft?.patchAnywayIds?.includes(host.id)),
	);
	const [submitting, setSubmitting] = useState(false);
	const [error, setError] = useState(null);
	const [result, setResult] = useState(null);

	const {
		data: preflight,
		isLoading,
		error: loadError,
	} = useQuery({
		queryKey: ["patching-preflight", host.id],
		queryFn: () => patchingAPI.getPreflight(host.id),
		staleTime: 10 * 1000,
		refetchInterval: result || submitting ? false : TIMING_REFRESH_MS,
	});

	const preflightOs = preflight?.os_type;
	useEffect(() => {
		if (preflightOs && reviewUnsupportedOs(preflightOs)) {
			onUnsupportedOs?.(preflightOs);
		}
	}, [preflightOs, onUnsupportedOs]);

	const locked = restartLock(preflight);
	const restart = locked
		? "never"
		: (restartChoice ?? defaultRestart(preflight));
	const noStartTime = Boolean(timingProblem(preflight));
	const delayed = scheduleDelayed(preflight) || noStartTime;
	const needsNow =
		noStartTime &&
		when !== "now" &&
		!waitsForApproval({ preflight, askApproval, restart });
	const selfApproves = Boolean(preflight) && onlyApprover(preflight, restart);
	const waitForApproval = askApproval && !selfApproves;
	const passedDryRun = draft?.passedDryRun;
	const notPassed = draft?.notPassed;
	const formatTime = (iso) => formatPlannedTime(iso);
	const sentences = preflight
		? reviewSentences({
				hostName,
				patchType,
				packageNames,
				preflight,
				when,
				restart,
				askApproval,
				formatTime,
			})
		: [];
	const blocked = preflight?.blocked || null;

	const finish = (navigateTo) => {
		if (result) {
			onSuccess?.(result.response.pending_approval ? "approval" : "patch", {
				runs: [
					{
						hostId: host.id,
						runId: result.response.patch_run_id,
						immediate: false,
						...(result.response.pending_approval
							? { awaitingApproval: true }
							: {}),
					},
				],
				deferred: true,
			});
		}
		onClose?.();
		if (navigateTo) navigate(navigateTo);
	};

	const close = () => {
		if (submitting) return;
		finish();
	};
	useDialogFocus(panelRef, { isOpen: true, onClose: close });

	const submit = async () => {
		setError(null);
		setSubmitting(true);
		try {
			const override =
				delayed && when === "now" ? { schedule_override: "immediate" } : {};
			const waits = Boolean(preflight.approval?.required) || waitForApproval;
			let response;
			let leftoverWarning = null;
			if (passedDryRun && !waits) {
				response = await patchingAPI.approveRun(passedDryRun.patch_run_id, {
					reboot_policy: restart,
					...override,
				});
			} else if (
				passedDryRun &&
				(passedDryRun.rebootPolicy || "never") === restart
			) {
				response = {
					patch_run_id: passedDryRun.patch_run_id,
					pending_approval: true,
					...(preflight.approval?.required
						? { four_eyes: FOUR_EYES_APPROVAL_REQUIRED }
						: {}),
				};
			} else {
				response = await patchingAPI.trigger(
					host.id,
					patchType,
					null,
					patchType === "patch_all" ? null : packageNames,
					{
						reboot_policy: restart,
						...(waitForApproval ? { pending_approval: true } : {}),
						...override,
					},
				);
				if (passedDryRun && response?.patch_run_id) {
					leftoverWarning = await patchingAPI
						.declineRun(passedDryRun.patch_run_id, REPLACED_REASON)
						.then(
							() => null,
							() => LEFTOVER_DRY_RUN_WARNING,
						);
				}
			}
			if (!response?.patch_run_id) {
				throw new Error("The server did not return a run for this host");
			}
			setResult({
				response,
				message: reviewResult({ response, hostName, preflight, formatTime }),
				warning: [
					snapshotWarningText(response.snapshot_warnings),
					leftoverWarning,
				]
					.filter(Boolean)
					.join(" "),
			});
		} catch (err) {
			setError(
				snapshotRefusalText(err) ||
					err?.response?.data?.error ||
					err?.message ||
					"Failed to start the patch",
			);
		} finally {
			setSubmitting(false);
		}
	};

	const label = preflight
		? submitLabel({ patchType, packageNames, preflight, askApproval, restart })
		: "Patch";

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
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-lg w-full mx-4 relative z-10 max-h-[85vh] flex flex-col"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex items-center justify-between flex-shrink-0">
						<h3
							id={titleId}
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
						>
							<Wrench className="h-5 w-5 text-primary-600" />
							{`Patch ${hostName}`}
						</h3>
						<button
							type="button"
							onClick={close}
							disabled={submitting}
							className="p-1 rounded hover:bg-secondary-100 dark:hover:bg-secondary-700 text-secondary-400 hover:text-secondary-600 disabled:opacity-50 disabled:cursor-not-allowed"
							aria-label="Close dialog"
						>
							<X className="h-5 w-5" />
						</button>
					</div>

					<div className="px-6 py-4 space-y-5 flex-1 overflow-y-auto">
						{result ? (
							<div role="status" className="flex items-start gap-3">
								<CheckCircle2 className="h-6 w-6 text-success-600 dark:text-success-400 flex-shrink-0" />
								<div className="space-y-2 text-sm text-secondary-900 dark:text-white [overflow-wrap:anywhere]">
									<p>{result.message}</p>
									{result.warning && (
										<p className="text-warning-700 dark:text-warning-300">
											{result.warning}
										</p>
									)}
								</div>
							</div>
						) : isLoading ? (
							<div className="page-fallback-delayed flex justify-center py-8">
								<RefreshCw className="h-6 w-6 animate-spin text-primary-600" />
							</div>
						) : loadError ? (
							<p
								role="alert"
								className="text-sm text-danger-700 dark:text-danger-300"
							>
								Could not check this host before patching. Use the step-by-step
								wizard instead.
							</p>
						) : (
							<>
								{notice && (
									<p className="flex items-start gap-2 text-sm text-secondary-600 dark:text-secondary-300">
										<Info className="h-4 w-4 mt-0.5 flex-shrink-0" />
										{notice}
									</p>
								)}
								<div
									data-testid="patch-review-sentences"
									className="rounded-md bg-secondary-50 dark:bg-secondary-700/40 border border-secondary-200 dark:border-secondary-600 p-3 space-y-1"
								>
									{sentences.map((line) => (
										<p
											key={line}
											className="text-sm text-secondary-900 dark:text-white"
										>
											{line}
										</p>
									))}
								</div>

								{passedDryRun && (
									<div data-testid="patch-review-dry-run">
										<p className="mb-2 flex items-start gap-2 text-sm text-secondary-600 dark:text-secondary-300">
											<CheckCircle2 className="h-4 w-4 mt-0.5 flex-shrink-0 text-success-600 dark:text-success-400" />
											{dryRunPassedText(passedDryRun)}
										</p>
										<RemovedPackagesNotice
											run={passedDryRun}
											compact
											truncatedText="The step-by-step wizard has the full output."
										/>
									</div>
								)}
								{notPassed && (
									<div
										data-testid="patch-review-dry-run"
										className="rounded-md overflow-hidden border border-b-0 border-warning-200 dark:border-warning-700"
									>
										<PatchAnywayRow
											hostLabel={hostName}
											reason={notPassedText(notPassed)}
											checked={patchAnyway}
											onToggle={() => setPatchAnyway((prev) => !prev)}
											disabled={submitting}
										/>
									</div>
								)}

								{delayed &&
									!preflight?.approval?.required &&
									!waitForApproval && (
										<Section title="When">
											<RadioRow
												name="patch-when"
												value="window"
												checked={when === "window"}
												disabled={noStartTime}
												onChange={setWhen}
											>
												{noStartTime
													? "At the time set for this host (none is set)"
													: `At the time set for this host (${formatTime(preflight.schedule.run_at)})`}
											</RadioRow>
											<RadioRow
												name="patch-when"
												value="now"
												checked={when === "now"}
												onChange={setWhen}
											>
												{noStartTime ? "Run immediately" : "Now"}
											</RadioRow>
										</Section>
									)}

								<Section title="Reboot">
									{RESTART_CHOICES.map((c) => (
										<RadioRow
											key={c.value}
											name="patch-restart"
											value={c.value}
											checked={restart === c.value}
											disabled={Boolean(locked) && c.value !== "never"}
											onChange={setRestart}
										>
											{c.label}
											{c.value === preflight?.reboot?.default_policy &&
												!locked && (
													<span className="ml-1 text-xs text-secondary-500 dark:text-secondary-400">
														(this host's policy)
													</span>
												)}
										</RadioRow>
									))}
									{locked && (
										<p className="text-xs text-secondary-500 dark:text-secondary-400">
											{locked}
										</p>
									)}
									{restart !== "never" && isProxmoxVE(preflightOs) && (
										<p className="text-xs text-warning-700 dark:text-warning-300">
											{PROXMOX_VE_REBOOT_WARNING}
										</p>
									)}
								</Section>

								{!preflight?.approval?.required && (
									<Section title="Approval">
										{selfApproves ? (
											<p
												data-testid="patch-review-only-approver"
												className="text-sm text-secondary-600 dark:text-secondary-300"
											>
												{ONLY_APPROVER_NOTE}
											</p>
										) : (
											<>
												<RadioRow
													name="patch-approval"
													value="no"
													checked={!askApproval}
													onChange={() => setAskApproval(false)}
												>
													Run without approval
												</RadioRow>
												<RadioRow
													name="patch-approval"
													value="yes"
													checked={askApproval}
													onChange={() => setAskApproval(true)}
												>
													Wait for approval before it runs
												</RadioRow>
											</>
										)}
									</Section>
								)}

								{error && (
									<div
										role="alert"
										className="p-3 bg-danger-50 dark:bg-danger-900/40 border border-danger-300 dark:border-danger-700 rounded-md text-sm text-danger-700 dark:text-danger-200"
									>
										{error}
									</div>
								)}
							</>
						)}
					</div>

					<div className="px-6 py-4 border-t border-secondary-200 dark:border-secondary-600 flex flex-col-reverse gap-3 sm:flex-row sm:items-center sm:justify-between flex-shrink-0">
						{result ? (
							<>
								<button
									type="button"
									onClick={() => finish()}
									className="btn-outline min-h-[44px]"
								>
									Done
								</button>
								<button
									type="button"
									onClick={() =>
										finish(`/patching/runs/${result.response.patch_run_id}`)
									}
									className="btn-primary min-h-[44px]"
								>
									View run
								</button>
							</>
						) : (
							<>
								<button
									type="button"
									onClick={() => {
										if (submitting) return;
										onUseWizard?.({
											restart: preflight ? restart : restartChoice,
											when,
											askApproval,
											patchAnywayIds: patchAnyway ? [host.id] : [],
										});
									}}
									className="text-sm text-primary-600 dark:text-primary-400 hover:underline inline-flex items-center gap-1.5 min-h-[44px] sm:min-h-0"
								>
									<ListChecks className="h-4 w-4" />
									Use the step-by-step wizard
								</button>
								{blocked ? (
									<p
										data-testid="patch-review-blocked"
										className="text-sm text-secondary-700 dark:text-secondary-200 sm:text-right"
									>
										{blocked.message}
										{preflight?.active_run?.id && (
											<>
												{" "}
												<Link
													to={`/patching/runs/${preflight.active_run.id}`}
													onClick={() => onClose?.()}
													className="text-primary-600 dark:text-primary-400 hover:underline"
												>
													View that run
												</Link>
											</>
										)}
									</p>
								) : (
									<button
										type="button"
										onClick={submit}
										disabled={
											!preflight ||
											submitting ||
											needsNow ||
											(notPassed && !patchAnyway)
										}
										className="btn-primary inline-flex items-center justify-center gap-1.5 min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
									>
										{submitting && (
											<RefreshCw className="h-4 w-4 animate-spin" />
										)}
										{submitting ? "Starting…" : label}
									</button>
								)}
							</>
						)}
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default SingleHostPatchReview;
