import {
	Ban,
	PlayCircle,
	RefreshCw,
	RotateCcw,
	ShieldCheck,
	Square,
} from "lucide-react";
import { useId, useState } from "react";
import { useNavigate } from "react-router-dom";
import RemovedPackagesNotice from "../../../components/patching/RemovedPackagesNotice";
import { useAuth } from "../../../contexts/AuthContext";
import { useConfirm } from "../../../contexts/ConfirmContext";
import { useToast } from "../../../contexts/ToastContext";
import { offerImmediate } from "../../../utils/offerImmediate";
import { patchingAPI } from "../../../utils/patchingApi";
import { runHostName } from "../../../utils/runOutcome";
import FleetNotice from "../fleet/FleetNotice";
import ClientDeclineDialog from "./ClientDeclineDialog";
import ClientRefusal from "./ClientRefusal";
import {
	approvalRefusal,
	isAccessLost,
	NO_START_TIME_OFFER,
	REFUSALS,
	useClientAction,
} from "./clientActions";
import { reviewLines, runActions, stopWarning } from "./clientRuns";
import { windowClosedText } from "./clientWindow";

const ActionButton = ({
	icon: Icon,
	pending = false,
	disabled,
	onClick,
	className,
	children,
}) => (
	<button
		type="button"
		onClick={onClick}
		disabled={disabled || pending}
		aria-busy={pending || undefined}
		className={`${className} min-h-[44px] justify-center gap-2 disabled:cursor-not-allowed disabled:opacity-50 md:min-h-0`}
	>
		{pending ? (
			<RefreshCw className="h-4 w-4 animate-spin" aria-hidden="true" />
		) : (
			<Icon className="h-4 w-4" aria-hidden="true" />
		)}
		{children}
	</button>
);

const ReviewCard = ({ run, approve, onDecline }) => {
	const titleId = useId();
	const { user } = useAuth();
	const blocked = approvalRefusal(run.approval) || windowClosedText(run);
	return (
		<section
			aria-labelledby={titleId}
			className="flex items-start gap-3 rounded-lg border border-warning-200 bg-warning-50 p-4 dark:border-warning-600 dark:bg-warning-900/30"
		>
			<ShieldCheck
				aria-hidden="true"
				className="mt-0.5 h-5 w-5 flex-shrink-0 text-warning-600 dark:text-warning-400"
			/>
			<div className="min-w-0 flex-1 text-sm text-warning-900 dark:text-warning-100">
				<h2 id={titleId} className="font-semibold">
					{blocked ? "Waiting for approval" : "Review before approving"}
				</h2>
				<ul className="mt-2 flex flex-col gap-1">
					{reviewLines(run, user?.username).map((line) => (
						<li key={line}>{line}</li>
					))}
				</ul>
				{blocked && <p className="mt-3 font-medium">{blocked}</p>}
				<div className="mt-3 flex flex-col gap-2 sm:flex-row">
					{!blocked && (
						<ActionButton
							icon={PlayCircle}
							pending={approve.isPending}
							onClick={() => approve.mutate()}
							className="btn-primary"
						>
							Approve and patch
						</ActionButton>
					)}
					<ActionButton
						icon={Ban}
						disabled={approve.isPending}
						onClick={onDecline}
						className="btn-outline"
					>
						Decline
					</ActionButton>
				</div>
			</div>
		</section>
	);
};

const retryRun = async (id, opts) => {
	try {
		return await (opts
			? patchingAPI.retryRun(id, opts)
			: patchingAPI.retryRun(id));
	} catch (error) {
		const data = error.response?.data;
		if (data?.code === "already_retried" && data.patch_run_id) return data;
		throw error;
	}
};

const ClientRunActions = ({ run }) => {
	const navigate = useNavigate();
	const confirm = useConfirm();
	const toast = useToast();
	const [declining, setDeclining] = useState(false);
	const [accessLost, setAccessLost] = useState(false);
	const onRefused = (error) => {
		if (isAccessLost(error)) setAccessLost(true);
	};
	const can = runActions(run, accessLost);
	const open = (text) => (result) => {
		if (!result) return;
		if (result.code) toast.info("This run was already retried");
		else toast.success(text);
		if (result.patch_run_id) navigate(`/patching/runs/${result.patch_run_id}`);
	};

	const approve = useClientAction({
		run: () =>
			offerImmediate(
				confirm,
				(opts) =>
					opts
						? patchingAPI.approveRun(run.id, opts)
						: patchingAPI.approveRun(run.id),
				NO_START_TIME_OFFER,
			),
		onDone: open("Approved"),
		onRefused,
	});
	const retry = useClientAction({
		run: () =>
			offerImmediate(
				confirm,
				(opts) => retryRun(run.id, opts),
				NO_START_TIME_OFFER,
			),
		onDone: open("Patch requested"),
		onRefused,
	});
	const stop = useClientAction({
		run: () => patchingAPI.stopRun(run.id),
		onDone: () => toast.success("Run stopped"),
		onRefused,
	});

	const closed = windowClosedText(run);
	const refused = approve.error || stop.error || retry.error;

	const askStop = async () => {
		const sure = await confirm({
			title: "Stop this run",
			subtitle: runHostName(run),
			message: stopWarning(run),
			confirmLabel: "Stop run",
			cancelLabel: "Go back",
		});
		if (sure) stop.mutate();
	};

	return (
		<>
			<RemovedPackagesNotice
				run={run}
				truncatedText="The list is cut short. Your provider can see all of it."
			/>
			{can.notYours && (
				<FleetNotice tone="info">{REFUSALS.not_your_run}</FleetNotice>
			)}
			{(can.lostAccess || accessLost) && !refused && (
				<FleetNotice tone="info">{REFUSALS.no_permission}</FleetNotice>
			)}
			{can.decide && (
				<ReviewCard
					run={run}
					approve={approve}
					onDecline={() => setDeclining(true)}
				/>
			)}
			{can.cause && (
				<FleetNotice tone="info">Likely cause: {can.cause}.</FleetNotice>
			)}
			{can.retry && closed && (
				<FleetNotice tone="info" role="status">
					{closed}
				</FleetNotice>
			)}
			{(can.stop || can.retry) && (
				<div className="flex flex-col gap-2 sm:flex-row">
					{can.stop && (
						<ActionButton
							icon={Square}
							pending={stop.isPending}
							onClick={askStop}
							className="btn-danger"
						>
							Stop run
						</ActionButton>
					)}
					{can.retry && (
						<ActionButton
							icon={RotateCcw}
							pending={retry.isPending}
							disabled={Boolean(closed)}
							onClick={() => retry.mutate()}
							className="btn-primary"
						>
							Retry
						</ActionButton>
					)}
				</div>
			)}
			<ClientRefusal
				error={approve.error}
				fallback="Could not approve the run"
			/>
			<ClientRefusal error={stop.error} fallback="Could not stop the run" />
			<ClientRefusal error={retry.error} fallback="Could not retry the run" />
			{declining && (
				<ClientDeclineDialog
					run={run}
					onClose={() => setDeclining(false)}
					onRefused={onRefused}
				/>
			)}
		</>
	);
};

export default ClientRunActions;
