import { Play } from "lucide-react";
import { loadState } from "../../utils/loadErrors";
import { formatPlannedTime } from "../../utils/plannedTime";
import { startedByCredential } from "../../utils/runOutcome";
import LoadError from "../LoadError";
import CutText, { ONE_LINE } from "../ui/CutText";
import Tooltip from "../ui/Tooltip";
import { scanModeText } from "./HostIntegrationsCard";
import OverviewCard, { Field } from "./OverviewCard";

const withStarter = (text, run) =>
	run?.api_credential_name
		? `${text.replace(/\.$/, "")}. ${startedByCredential(run)}`
		: text;

const HostComplianceCard = ({
	latestQuery,
	lastScan,
	scanner,
	scannerInfo,
	mode,
	profileName,
	scan,
	feedback,
	link,
	className,
}) => {
	const latest = latestQuery.data;
	return (
		<OverviewCard
			title="Compliance"
			link={link}
			className={className}
			actions={
				scan.allowed && (
					<button
						type="button"
						onClick={scan.run}
						disabled={scan.disabled}
						title={scan.title}
						className="btn-outline gap-2 text-sm md:py-1 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
					>
						<Play className="h-4 w-4" />
						{scan.pending ? "Starting…" : "Run scan"}
					</button>
				)
			}
		>
			{loadState(latestQuery) !== "forbidden" && (
				<LoadError query={latestQuery} what="the latest scan" compact />
			)}
			{lastScan?.status === "failed" && (
				<p className="mb-3 text-sm text-warning-700 dark:text-warning-300">
					<CutText
						text={withStarter(
							`Last scan did not complete: ${lastScan.error_message || "Scan failed"}`,
							lastScan,
						)}
						className={ONE_LINE}
					/>
				</p>
			)}
			<div className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-3 gap-x-4 gap-y-3 lg:gap-y-2">
				<Field label="Scanner">
					<span
						className={`px-2 py-0.5 rounded text-xs font-medium ${scanner.className}`}
					>
						{scanner.label}
					</span>
				</Field>
				<Field label="Scans">{scanModeText(mode)}</Field>
				<Field label="Last result">
					{latest
						? `${latest.passed ?? 0} passed, ${latest.failed ?? 0} failed`
						: latest === null
							? "No scans yet"
							: "-"}
				</Field>
				<Field label="Last scan">
					<CutText
						text={withStarter(
							latest?.completed_at
								? formatPlannedTime(latest.completed_at)
								: "-",
							latest,
						)}
						className={ONE_LINE}
					/>
				</Field>
				{profileName && (
					<Field label="Profile for next scan">
						<CutText text={profileName} className={ONE_LINE} />
					</Field>
				)}
				{scannerInfo?.content_file && (
					<Field label="Content file in use">
						<Tooltip content={scannerInfo.content_file} className="break-all">
							<button
								type="button"
								className="max-w-full cursor-default text-left font-mono break-all lg:truncate rounded focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-500"
							>
								{scannerInfo.content_file.split("/").pop()}
							</button>
						</Tooltip>
					</Field>
				)}
			</div>
			{feedback && (
				<p
					role="status"
					className={`mt-3 text-sm ${
						feedback.isError
							? "text-danger-700 dark:text-danger-300"
							: "text-success-700 dark:text-success-300"
					}`}
				>
					{feedback.text}
				</p>
			)}
		</OverviewCard>
	);
};

export default HostComplianceCard;
