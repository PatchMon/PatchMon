import { AlertTriangle, RefreshCw } from "lucide-react";
import ConnectionHelp from "./ConnectionHelp";
import OfflineLicenceSteps from "./OfflineLicenceSteps";
import PortalButton from "./PortalButton";

const ReturnedClaimNotice = ({ claim, status, portalHref, onChanged }) => {
	const { view, retry, dismiss } = claim;
	const working = view.phase === "working";
	const waiting = view.phase === "waiting";
	const offline =
		waiting && status.offline_files === true && status.actions?.upload;

	return (
		<div
			role="status"
			className={view.phase === "idle" ? "sr-only" : undefined}
		>
			{working && (
				<div className="card flex items-center gap-3 p-4 text-sm text-secondary-900 dark:text-white">
					<RefreshCw className="h-5 w-5 flex-shrink-0 animate-spin text-primary-600" />
					{view.trusted
						? "Installing your licence from the PatchMon portal..."
						: "Checking the licence from the PatchMon portal..."}
				</div>
			)}
			{(waiting || view.phase === "failed") && (
				<section className="card flex flex-col gap-4 border-l-4 border-l-warning-500 p-4 text-sm text-secondary-700 sm:p-6 dark:text-secondary-200">
					<h2 className="flex items-start gap-2 text-lg font-medium text-secondary-900 dark:text-white">
						<AlertTriangle
							className="mt-1 h-5 w-5 flex-shrink-0 text-warning-600 dark:text-warning-400"
							aria-hidden="true"
						/>
						{waiting && view.trusted
							? "Your licence is registered, but it couldn't be installed on this server"
							: "The licence from the PatchMon portal couldn't be installed on this server"}
					</h2>
					{waiting ? (
						<>
							<ConnectionHelp
								state={view.state}
								status={status}
								message={view.message}
								unreachable={view.unreachable}
								withOffline
							/>
							<p>
								When this works, click Try again. The portal's link works for a
								short time only: if it has expired, go back to the portal and
								choose Connect my server again.
							</p>
						</>
					) : (
						<p>{view.message}</p>
					)}
					<div className="flex flex-wrap gap-2">
						{waiting && (
							<button
								type="button"
								onClick={retry}
								className="btn-primary min-h-[44px]"
							>
								Try again
							</button>
						)}
						<PortalButton href={portalHref}>Open the portal</PortalButton>
						<button
							type="button"
							onClick={dismiss}
							className="btn-outline min-h-[44px]"
						>
							Dismiss
						</button>
					</div>
					{offline && (
						<div className="flex flex-col gap-3 border-t border-secondary-200 pt-4 dark:border-secondary-600">
							<h3 className="font-medium text-secondary-900 dark:text-white">
								If this server has to stay offline, ask for an offline licence
								file
							</h3>
							<OfflineLicenceSteps
								status={status}
								portalHref={portalHref}
								registered={view.trusted}
								onInstalled={onChanged}
							/>
						</div>
					)}
				</section>
			)}
		</div>
	);
};

export default ReturnedClaimNotice;
