import { useQuery } from "@tanstack/react-query";
import { Wrench } from "lucide-react";
import { useState } from "react";
import { useNavigate } from "react-router-dom";
import Toggle from "../../../components/ui/Toggle";
import { useAuth } from "../../../contexts/AuthContext";
import { useConfirm } from "../../../contexts/ConfirmContext";
import { useToast } from "../../../contexts/ToastContext";
import { offerImmediate } from "../../../utils/offerImmediate";
import {
	leftOutLines,
	patchAllCountText,
} from "../../../utils/patchAllLeftOut";
import { patchingAPI } from "../../../utils/patchingApi";
import { RESTART_CHOICES } from "../../../utils/patchReview";
import FleetDialog, { CancelButton, SubmitButton } from "../fleet/FleetDialog";
import FleetNotice from "../fleet/FleetNotice";
import ClientChoice from "./ClientChoice";
import ClientPackagePicker from "./ClientPackagePicker";
import ClientRefusal from "./ClientRefusal";
import { NO_START_TIME_OFFER, useClientAction } from "./clientActions";
import {
	isWindowsHost,
	patchSupport,
	pendingPackages,
	restartBlocked,
	windowsPackagesQuery,
} from "./clientPatch";
import { windowClosedText, windowEndText } from "./clientWindow";

const Hint = ({ children }) => (
	<p className="text-sm text-secondary-600 dark:text-secondary-300">
		{children}
	</p>
);

const ClientPatchDialog = ({ host, canReboot, onClose }) => {
	const navigate = useNavigate();
	const toast = useToast();
	const confirm = useConfirm();
	const { canViewPackages } = useAuth();
	const [what, setWhat] = useState("all");
	const [chosen, setChosen] = useState(() => new Set());
	const [check, setCheck] = useState(true);
	const [restart, setRestart] = useState("never");
	const name = host.friendly_name || host.hostname;
	const windows = isWindowsHost(host);
	const {
		data: windowsRows,
		isLoading: listLoading,
		error: listError,
	} = useQuery({
		...windowsPackagesQuery(host.id),
		enabled: windows && canViewPackages(),
	});
	const rows = (windows ? windowsRows : pendingPackages(host)) ?? [];
	const support = patchSupport(host);
	const canChoose = support.canChoose && rows.length > 0;
	const all = what === "all";
	const names = rows.map((row) => row.name).filter((name) => chosen.has(name));
	const canCheck = all
		? support.canCheckAll
		: names.length <= support.checkLimit;
	const closed = windowClosedText(host);
	const dryRun = canCheck && (check || Boolean(closed));
	const blocked = restartBlocked(host, canReboot);
	const ends = windowEndText(host, {
		rebootAfter: !blocked && restart !== "never",
	});
	const hint = all ? support.removalHint : support.partialHint;

	const patch = useClientAction({
		run: () =>
			offerImmediate(
				confirm,
				(opts) =>
					patchingAPI.trigger(
						host.id,
						all ? "patch_all" : "patch_package",
						null,
						all ? null : names,
						{
							dry_run: dryRun,
							reboot_policy: blocked ? "never" : restart,
							...opts,
						},
					),
				NO_START_TIME_OFFER,
			),
		onDone: (result) => {
			if (!result) return;
			toast.success(dryRun ? "Check started" : "Patch requested");
			onClose();
			navigate(`/patching/runs/${result.patch_run_id}`);
		},
	});
	const ready = (all || names.length > 0) && (dryRun || !closed);

	return (
		<FleetDialog
			title={`Patch ${name}`}
			icon={Wrench}
			onClose={onClose}
			onSubmit={() => ready && !patch.isPending && patch.mutate()}
			footer={
				<>
					<CancelButton onClick={onClose} />
					<SubmitButton pending={patch.isPending} disabled={!ready}>
						{dryRun ? "Start check" : "Patch"}
					</SubmitButton>
				</>
			}
		>
			{closed && (
				<FleetNotice tone="info" role="status">
					{closed} Until then you can only check what a patch would change.
				</FleetNotice>
			)}
			{canChoose ? (
				<ClientChoice
					legend="What to install"
					value={what}
					onChange={setWhat}
					options={[
						{
							value: "all",
							label: "All pending updates",
							hint: support.allHint,
						},
						{ value: "some", label: "Only packages I choose" },
					]}
				/>
			) : (
				<Hint>
					{support.allHint ||
						"All pending updates on this host will be installed."}
				</Hint>
			)}
			{all && host.patch_all && (
				<div className="space-y-1 text-sm text-secondary-600 dark:text-secondary-300">
					<p>{patchAllCountText(host.patch_all)}</p>
					{leftOutLines(
						host.patch_all.left_out,
						"“Only packages I choose”",
					).map(({ reason, text, choose }) => (
						<p key={reason}>
							{text}
							{choose && canChoose && ` ${choose}`}
						</p>
					))}
				</div>
			)}
			{listLoading && <Hint>Loading the list of updates to choose from.</Hint>}
			{listError && !windowsRows && (
				<FleetNotice role="status">
					The list of updates did not load, so you cannot choose single ones
					now. Close this and open it again to retry.
				</FleetNotice>
			)}
			{!all && (
				<ClientPackagePicker rows={rows} chosen={chosen} onChange={setChosen} />
			)}
			{hint && <FleetNotice>{hint}</FleetNotice>}

			{canCheck ? (
				<Toggle
					checked={dryRun}
					disabled={Boolean(closed)}
					onChange={setCheck}
					label="Check first"
					description="The host reports what would change. Nothing is installed until you approve it."
				/>
			) : (
				<Hint>
					{canChoose
						? `This patch ${closed ? "would start" : "starts"} without a check first. A check is possible for up to ${support.checkLimit} chosen packages.`
						: `This patch ${closed ? "would start" : "starts"} without a check first.`}
				</Hint>
			)}

			{blocked ? (
				<Hint>This patch does not reboot the host. {blocked}</Hint>
			) : (
				<ClientChoice
					legend="Afterwards"
					value={restart}
					onChange={setRestart}
					options={RESTART_CHOICES}
				/>
			)}
			{ends && !dryRun && <Hint>{ends}</Hint>}
			<ClientRefusal error={patch.error} fallback="Could not start the patch" />
		</FleetDialog>
	);
};

export default ClientPatchDialog;
