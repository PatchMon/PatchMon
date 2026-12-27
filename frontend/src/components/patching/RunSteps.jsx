import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
	AlertTriangle,
	Camera,
	ChevronRight,
	RefreshCw,
	Trash2,
} from "lucide-react";
import { useId } from "react";
import { Link } from "react-router-dom";
import { useConfirm } from "../../contexts/ConfirmContext";
import { useToast } from "../../contexts/ToastContext";
import { useHypervisorPlatform } from "../../hooks/useHypervisorPlatform";
import { formatDate, formatRelativeTime } from "../../utils/api";
import { hypervisorAPI, invalidateHypervisor } from "../../utils/hypervisorApi";
import {
	apiErrorText,
	deleteProblem,
	guestLeft,
	guestTitle,
	isGuestStuck,
	nodeIsGone,
	onNode,
	reasonInfo,
	rollbackHelp,
	snapshotState,
	stepCode,
	stuckCode,
} from "../../utils/hypervisorText";
import {
	endedBeforePatching,
	failedStep,
	patchedWithoutSnapshot,
} from "../../utils/runPhases";
import LoadError from "../LoadError";
import GuideLink from "../ui/GuideLink";

const LABEL = "text-xs text-secondary-600 dark:text-secondary-300";
const VALUE =
	"mt-0.5 text-sm text-secondary-900 dark:text-white [overflow-wrap:anywhere]";

const Row = ({ label, children }) => (
	<div>
		<dt className={LABEL}>{label}</dt>
		<dd className={VALUE}>{children}</dd>
	</div>
);

const OUTDATED =
	"PatchMon could not load the present state of this snapshot, so this may be out of date.";

const deleteDialog = (snapshot) => {
	if (nodeIsGone(snapshot)) {
		return {
			title: "Delete this snapshot from PatchMon",
			message: `${snapshot.node_name} is no longer in PatchMon, so nothing is deleted there. Remove ${snapshot.name} on ${snapshot.node_name} by hand first. PatchMon then only closes its record.`,
		};
	}
	if (guestLeft(snapshot)) {
		return {
			title: "Delete this snapshot",
			message: `PatchMon looks for the guest of ${snapshot.name} first. If that guest was deleted, only the record of the snapshot is closed.${snapshot.clustered ? " Check nodes that PatchMon does not manage first." : ""}`,
		};
	}
	return {
		title: "Delete this snapshot",
		message: `Delete ${snapshot.name}? You can then no longer go back to how the guest was before this run. The guest itself is not changed.`,
	};
};

export const useDeleteSnapshot = (onDeleted) => {
	const confirm = useConfirm();
	const toast = useToast();
	const queryClient = useQueryClient();
	const mutation = useMutation({
		mutationFn: (snapshot) => hypervisorAPI.deleteSnapshot(snapshot.id),
		onSuccess: (res, snapshot) => {
			if (res?.data?.state === "missing") {
				toast.info(
					nodeIsGone(snapshot)
						? `PatchMon closed the record of this snapshot. Nothing was deleted on ${snapshot.node_name}. If the snapshot is still there, remove it by hand.`
						: "The guest is not on that hypervisor any more, so PatchMon closed the record of this snapshot. Nothing was deleted on a hypervisor.",
				);
			} else {
				toast.success("The snapshot is being deleted");
			}
			onDeleted?.();
		},
		onError: (err) =>
			toast.error(apiErrorText(err, "Could not delete the snapshot")),
		onSettled: () => {
			invalidateHypervisor(queryClient);
			queryClient.invalidateQueries({ queryKey: ["guest-snapshots"] });
			queryClient.invalidateQueries({ queryKey: ["patching-run"] });
		},
	});
	const ask = async (snapshot, outdated) => {
		const dialog = deleteDialog(snapshot);
		const ok = await confirm({
			...dialog,
			message: outdated ? `${OUTDATED} ${dialog.message}` : dialog.message,
			confirmLabel: "Delete snapshot",
		});
		if (ok) mutation.mutate(snapshot);
	};
	return { ask, pending: mutation.isPending };
};

const ofDeletedHost = (snapshot) => snapshot.host_id === null;

const ConfirmThawed = ({ snapshot }) => {
	const confirm = useConfirm();
	const toast = useToast();
	const queryClient = useQueryClient();
	const mutation = useMutation({
		mutationFn: () => hypervisorAPI.confirmThawed(snapshot.id),
		onSuccess: () => toast.success("Saved that the guest is running again"),
		onError: (err) =>
			toast.error(apiErrorText(err, "Could not save your confirmation")),
		onSettled: () => {
			queryClient.invalidateQueries({ queryKey: ["guest-snapshots"] });
			queryClient.invalidateQueries({ queryKey: ["patching-run"] });
		},
	});
	const ask = async () => {
		const ok = await confirm({
			title: "Confirm that the guest is running again",
			message: `Check first that programs in ${snapshot.host_name || guestTitle(snapshot)} can write to its disks. PatchMon then closes the alert${ofDeletedHost(snapshot) ? "" : " and may patch this host again"}. It changes nothing on the guest.`,
			confirmLabel: "The guest is running again",
			subtitle: "PatchMon cannot check this itself",
			variant: "primary",
		});
		if (ok) mutation.mutate();
	};
	return (
		<button
			type="button"
			onClick={ask}
			disabled={mutation.isPending}
			className="btn-outline w-fit min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
		>
			The guest is running again
		</button>
	);
};

export const RollbackHelp = ({ snapshot }) => {
	const { steps, command } = rollbackHelp(snapshot);
	return (
		<details className="group rounded-md border border-secondary-200 dark:border-secondary-600 p-3">
			<summary className="cursor-pointer text-sm font-medium text-secondary-900 dark:text-white min-h-[44px] md:min-h-0 flex items-center gap-2 [&::-webkit-details-marker]:hidden">
				<ChevronRight
					aria-hidden="true"
					className="h-4 w-4 flex-shrink-0 transition-transform group-open:rotate-90"
				/>
				How to go back to this snapshot
			</summary>
			<div className="mt-2 flex flex-col gap-3 text-sm text-secondary-700 dark:text-secondary-200 [overflow-wrap:anywhere]">
				<p>PatchMon does not roll back for you. Do it in the hypervisor:</p>
				<ol className="list-decimal pl-5 space-y-1">
					{steps.map((step) => (
						<li key={step}>{step}</li>
					))}
				</ol>
				{command && (
					<p>
						Or as root on {snapshot.node_name || "the hypervisor"}:{" "}
						<code className="rounded bg-secondary-100 dark:bg-secondary-900/60 px-2 py-1 font-mono text-xs text-secondary-900 dark:text-white">
							{command}
						</code>
					</p>
				)}
				<p className="flex items-start gap-2 text-warning-700 dark:text-warning-300">
					<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0" />
					<span>
						Everything written to the guest since the snapshot is lost, not only
						the updates.
						{!ofDeletedHost(snapshot) &&
							" Its next scheduled run installs the updates again, so change its policy first if you do not want that."}
					</span>
				</p>
			</div>
		</details>
	);
};

const UNSETTLED = new Set(["creating", "present", "deleting"]);

const keptReason = (runStatus) => {
	switch (runStatus) {
		case "cancelled":
			return "This run was stopped.";
		case "failed":
			return "This run failed.";
		case undefined:
			return "The last run did not finish, or the host was not healthy after it.";
		default:
			return "The host was not healthy after this run.";
	}
};

export const SnapshotDetails = ({
	snapshot,
	canManage,
	onDelete,
	deleting,
	stuckShown = false,
	runStatus,
	unused = false,
	earlier = false,
	outdated = false,
}) => {
	const live = UNSETTLED.has(snapshot.state);
	const stuck = live ? stuckCode(snapshot) : null;
	const orphan = live && nodeIsGone(snapshot);
	const known = stuck ? "stuck" : snapshot.state;
	const state = snapshotState(
		orphan && snapshot.state !== "present" ? "unknown" : known,
	);
	const present = snapshot.state === "present" && !stuck;
	const mounts = snapshot.uncovered_mounts ?? 0;
	const problem = stuck
		? reasonInfo(stuck, {
				host: snapshot.host_name,
				node: snapshot.node_name,
				label: snapshot.id_label,
				id: snapshot.external_id,
				since: snapshot.stuck_at,
				thawed: snapshot.thawed,
				hostDeleted: ofDeletedHost(snapshot),
				platform: snapshot.platform,
			})
		: null;
	return (
		<div className="flex flex-col gap-4">
			<dl className="grid grid-cols-1 sm:grid-cols-2 gap-4">
				<Row label="Snapshot">
					<span className="font-mono">{snapshot.name}</span>{" "}
					<span className={`${state.badge} w-fit`}>{state.label}</span>
				</Row>
				<Row label="Where">
					{guestTitle(snapshot)}
					{onNode({ name: snapshot.node_name })}
				</Row>
				{snapshot.taken_at && (
					<Row label="Taken">{formatDate(snapshot.taken_at)}</Row>
				)}
				{present && !unused && !orphan && snapshot.delete_after && (
					<Row label="Deleted automatically">
						<span title={formatDate(snapshot.delete_after)}>
							{Date.parse(snapshot.delete_after) > Date.now()
								? `${formatDate(snapshot.delete_after)} (${formatRelativeTime(snapshot.delete_after)})`
								: `Due since ${formatDate(snapshot.delete_after)}`}
						</span>
					</Row>
				)}
			</dl>
			{earlier && live && !stuck && !orphan && (
				<p className="text-sm text-secondary-700 dark:text-secondary-200">
					This snapshot was taken for an earlier run.
				</p>
			)}
			{unused && !stuck && !orphan && live && (
				<p className="text-sm text-secondary-700 dark:text-secondary-200">
					Nothing was patched, so PatchMon deletes this snapshot.
				</p>
			)}
			{present && !orphan && snapshot.healthy === false && (
				<p className="text-sm text-warning-700 dark:text-warning-300">
					{keptReason(runStatus)} PatchMon keeps the snapshot
					{snapshot.delete_after
						? ` until ${formatDate(snapshot.delete_after)}`
						: ""}
					, so that you can go back.
				</p>
			)}
			{snapshot.frozen === false && snapshot.kind === "vm" && (
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					The guest's files were not paused while the snapshot was taken. If it
					was running then, it starts after going back as it would after a power
					cut.
				</p>
			)}
			{mounts > 0 && (
				<p className="text-sm text-warning-700 dark:text-warning-300">
					{mounts === 1
						? "1 mounted folder of this container is not part of the snapshot. Going back does not change it."
						: `${mounts} mounted folders of this container are not part of the snapshot. Going back does not change them.`}
				</p>
			)}
			{stuck && !stuckShown && (
				<div
					role="alert"
					className="flex items-start gap-2 text-sm text-danger-700 dark:text-danger-300"
				>
					<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0" />
					<div className="min-w-0 [overflow-wrap:anywhere]">
						<p className="font-medium">{problem.text}</p>
						<p className="mt-0.5">
							<span className="font-medium">What to do: </span>
							{problem.fix}
						</p>
						<GuideLink href={problem.guide}>How to recover the guest</GuideLink>
					</div>
				</div>
			)}
			{live &&
				canManage &&
				snapshot.id &&
				snapshot.stuck_code === "guest_frozen" &&
				!outdated &&
				snapshot.thawed !== undefined &&
				snapshot.thawed !== false && <ConfirmThawed snapshot={snapshot} />}
			{orphan ? (
				<p className="text-sm text-danger-700 dark:text-danger-300 [overflow-wrap:anywhere]">
					{snapshot.node_name} is no longer in PatchMon, so PatchMon cannot
					delete this snapshot. Remove it there by hand
					{canManage && ", then delete it here to close its record"}.
				</p>
			) : (
				present &&
				(snapshot.last_code || snapshot.last_error) && (
					<p className="text-sm text-danger-700 dark:text-danger-300 [overflow-wrap:anywhere]">
						{snapshot.attempts > 1
							? `PatchMon tried ${snapshot.attempts} times to delete this snapshot and could not.`
							: "PatchMon tried to delete this snapshot and could not."}{" "}
						{deleteProblem(snapshot)}
						{snapshot.last_code !== "not_our_snapshot" &&
							" It tries again by itself."}
					</p>
				)
			)}
			{present && !orphan && canManage && guestLeft(snapshot) && (
				<p className="text-sm text-secondary-700 dark:text-secondary-200">
					If the guest was deleted, delete this snapshot here too. PatchMon then
					closes its record.
				</p>
			)}
			{present && !unused && <RollbackHelp snapshot={snapshot} />}
			{(present || orphan) &&
				snapshot.id &&
				(canManage ? (
					<button
						type="button"
						onClick={() => onDelete(snapshot, outdated)}
						disabled={deleting}
						aria-label={`Delete snapshot ${snapshot.name}`}
						className="btn-outline gap-2 w-fit text-danger-600 dark:text-danger-400 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
					>
						{deleting ? (
							<RefreshCw className="h-4 w-4 animate-spin" />
						) : (
							<Trash2 className="h-4 w-4" />
						)}
						Delete snapshot
					</button>
				) : (
					<p className="text-xs text-secondary-600 dark:text-secondary-300">
						{orphan ? "Closing its record" : "Deleting it sooner"} needs the
						"Manage Patching" permission.
					</p>
				))}
		</div>
	);
};

const NOT_ABOUT_SNAPSHOT = new Set(["window_closed", "guest_offline"]);

const SnapshotCard = ({ run, canManage, runQuery }) => {
	const outdated = runQuery?.isError === true;
	const titleId = useId();
	const { ask, pending } = useDeleteSnapshot();
	const platform = useHypervisorPlatform(
		run.guest_snapshot?.node_host_id,
		run.guest_snapshot?.platform,
	);
	const steps = Array.isArray(run.steps) ? run.steps : [];
	const snapshot = run.guest_snapshot;
	const own = snapshot?.patch_run_id === run.id;
	const failed = failedStep(run);
	const warned = steps.find(
		(s) => s.kind !== "health_check" && s.status === "warned",
	);
	const problem = failed ?? warned;
	const code = stepCode(run, problem);
	const stuck = isGuestStuck(code);
	const info = problem
		? reasonInfo(
				code,
				{
					host: run.hosts?.friendly_name || run.hosts?.hostname,
					node: snapshot?.node_name,
					label: snapshot?.id_label,
					id: snapshot?.external_id,
					since: snapshot?.stuck_at,
					thawed: snapshot?.thawed,
					platform,
					...problem.params,
				},
				problem.detail,
			)
		: null;
	return (
		<section
			aria-labelledby={titleId}
			className="card p-4 sm:p-6 flex flex-col gap-4"
		>
			<h3
				id={titleId}
				className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
			>
				<Camera className="h-5 w-5 text-primary-600" />
				Snapshot before patching
			</h3>
			{outdated && <LoadError query={runQuery} what="this run" compact />}
			{info && (
				<div
					className={`flex items-start gap-2 text-sm ${
						failed
							? "text-danger-700 dark:text-danger-300"
							: "text-warning-700 dark:text-warning-300"
					}`}
				>
					<AlertTriangle className="h-4 w-4 mt-0.5 flex-shrink-0" />
					<div className="min-w-0 [overflow-wrap:anywhere]">
						<p className="font-medium">
							{!failed
								? "Patched without a snapshot."
								: stuck
									? "This host was not patched, and its guest needs your attention."
									: NOT_ABOUT_SNAPSHOT.has(code)
										? "This host was not patched."
										: "This host was not patched, because no snapshot could be taken."}
						</p>
						<p className="mt-0.5">{info.text}</p>
						{info.fix && (
							<p className="mt-0.5">
								<span className="font-medium">What to do: </span>
								{info.fix}
							</p>
						)}
						{info.line && (
							<code className="mt-1 block font-mono text-xs">{info.line}</code>
						)}
						{info.guide && (
							<GuideLink href={info.guide}>How to recover the guest</GuideLink>
						)}
						{run.host_id && (
							<Link
								to={`/hosts/${encodeURIComponent(run.host_id)}`}
								className="mt-1 flex w-fit items-center min-h-[44px] md:min-h-0 font-medium text-primary-600 dark:text-primary-400 hover:underline"
							>
								Open the host
							</Link>
						)}
					</div>
				</div>
			)}
			{snapshot ? (
				<SnapshotDetails
					snapshot={snapshot}
					canManage={canManage}
					onDelete={ask}
					deleting={pending}
					stuckShown={stuck}
					outdated={outdated}
					runStatus={own ? run.status : undefined}
					unused={own && endedBeforePatching(run)}
					earlier={Boolean(snapshot.patch_run_id) && !own}
				/>
			) : (
				!problem && (
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						{patchedWithoutSnapshot(run) || run.status !== "running"
							? "There is no snapshot for this run."
							: steps.some(
										(s) =>
											s.kind === "guest_snapshot" && s.status === "running",
									)
								? "PatchMon is taking the snapshot now."
								: "PatchMon is getting ready to take the snapshot."}
					</p>
				)
			)}
		</section>
	);
};

const RunSteps = ({ run, canManage, runQuery }) =>
	run.steps?.length > 0 || run.guest_snapshot ? (
		<SnapshotCard run={run} canManage={canManage} runQuery={runQuery} />
	) : null;

export default RunSteps;
