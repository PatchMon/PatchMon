import { Play } from "lucide-react";
import { formatDate } from "../../utils/api";
import { loadState } from "../../utils/loadErrors";
import LoadError from "../LoadError";
import RunApiCredential from "../patching/RunApiCredential";
import { scanModeText } from "./HostIntegrationsCard";
import OverviewCard, { Field } from "./OverviewCard";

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
						className="btn-outline gap-2 text-sm min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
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
					Last scan did not complete: {lastScan.error_message || "Scan failed"}
					<RunApiCredential run={lastScan} />
				</p>
			)}
			<div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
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
					{latest?.completed_at ? formatDate(latest.completed_at) : "-"}
					{latest && <RunApiCredential run={latest} />}
				</Field>
				{profileName && (
					<Field label="Profile for the next manual scan">{profileName}</Field>
				)}
				{scannerInfo?.content_file && (
					<Field label="Content file in use">
						<span className="font-mono break-all">
							{scannerInfo.content_file}
						</span>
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
