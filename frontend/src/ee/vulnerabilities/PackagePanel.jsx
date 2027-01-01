import { Wrench } from "lucide-react";
import { useMemo } from "react";
import LoadingBlock from "../../components/ui/LoadingBlock";
import { FIX_TEXT, onlyUnconfirmed, UNCONFIRMED_TEXT } from "./fixState";
import { PanelCves, PanelHosts, PanelTitle, useInstalls } from "./panelParts";
import SidePanel from "./SidePanel";
import {
	EarlierText,
	ErrorPanel,
	KevBadge,
	SeverityBadge,
	StatusBadge,
} from "./shared";
import { packageLimitText } from "./vulnUtils";

const PackagePanel = ({
	pkg,
	canPatch,
	patching,
	onClose,
	onPatch,
	onOpenCve,
	onViewCves,
}) => {
	const installs = useInstalls(pkg.name);
	const hosts = useMemo(
		() => [
			...new Map(
				(installs.data ?? []).map((i) => [
					i.host_id,
					{ id: i.host_id, hostname: i.hostname },
				]),
			).values(),
		],
		[installs.data],
	);
	return (
		<SidePanel
			title={<span className="font-mono">{pkg.name}</span>}
			closeLabel="Close package details"
			onClose={onClose}
			badges={
				<>
					<SeverityBadge severity={pkg.max_severity} />
					<StatusBadge status={pkg.fix} />
					<KevBadge kev={pkg.kev > 0} />
				</>
			}
		>
			<p className="text-sm text-secondary-700 dark:text-white/90 [overflow-wrap:anywhere]">
				{(pkg.offered_fix_version || pkg.fix_version) && (
					<>
						Fixed in{" "}
						<span className="font-mono">
							{pkg.offered_fix_version || pkg.fix_version}
						</span>
						.{" "}
					</>
				)}
				{onlyUnconfirmed(pkg) ? UNCONFIRMED_TEXT : FIX_TEXT[pkg.fix]}
			</p>
			<EarlierText row={pkg} />
			{packageLimitText(pkg) && (
				<p className="text-sm text-secondary-600 dark:text-white/80">
					{packageLimitText(pkg)}
				</p>
			)}
			{pkg.unconfirmed > 0 && !onlyUnconfirmed(pkg) && (
				<p className="text-sm text-secondary-500 dark:text-white/70">
					{pkg.unconfirmed.toLocaleString("en-GB")}{" "}
					{pkg.unconfirmed === 1 ? "more CVE is" : "more CVEs are"} not
					confirmed by the distribution yet, and not counted.
				</p>
			)}
			{canPatch && (
				<button
					type="button"
					onClick={onPatch}
					disabled={patching}
					className="btn-primary gap-2 min-h-[44px] sm:min-h-[36px] disabled:opacity-50 disabled:cursor-not-allowed"
				>
					<Wrench className="h-4 w-4" />
					Patch {pkg.name}
				</button>
			)}
			{pkg.binaries?.length > 0 && (
				<section>
					<PanelTitle>
						Installed as ({pkg.binaries.length.toLocaleString("en-GB")})
					</PanelTitle>
					<p className="font-mono text-xs text-secondary-700 dark:text-white/90 [overflow-wrap:anywhere]">
						{pkg.binaries.join(", ")}
					</p>
				</section>
			)}
			<PanelCves
				key={pkg.name}
				title="CVEs"
				query={{ package: pkg.name }}
				onOpenCve={onOpenCve}
				onViewAll={() => onViewCves(pkg.name)}
			/>
			{installs.isLoading ? (
				<LoadingBlock className="h-24" />
			) : installs.error && !installs.data ? (
				<ErrorPanel
					error={installs.error}
					onRetry={installs.refetch}
					title="Could not load the hosts"
				/>
			) : (
				<PanelHosts
					key={`hosts-${pkg.name}`}
					hosts={hosts}
					installs={installs.data}
					showWindow={canPatch}
				/>
			)}
		</SidePanel>
	);
};

export default PackagePanel;
