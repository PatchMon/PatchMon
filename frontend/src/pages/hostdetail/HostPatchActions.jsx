import { useQueryClient } from "@tanstack/react-query";
import { RefreshCw, Shield, Wrench } from "lucide-react";
import { useEffect, useId, useState } from "react";
import PatchWizard from "../../components/PatchWizard";
import PatchAllLeftOut from "../../components/patching/PatchAllLeftOut";
import { APP_STORE_PATCH_NOTE, macRowSource } from "../../ee/macos/macosAgent";
import { fetchHostPackages } from "../../utils/hostPackages";
import { hostIsWindows } from "../../utils/hostPlatform";
import { onlyLeftOut, patchAllCount } from "../../utils/patchAllLeftOut";
import {
	isPacmanHost,
	PACMAN_SELECTED_PATCH_UNSUPPORTED,
} from "../../utils/patchSupport";
import { windowsPatchInfo } from "../../utils/windowsPatching";

export const OFFLINE_REASON = "Agent must be connected to patch";

export const hostSecurityPackagesKey = (hostId) => [
	"host-security-packages",
	hostId,
];

export const fetchHostSecurityPackages = (hostId) =>
	fetchHostPackages(hostId, { isSecurityUpdate: "true" });

export const securityPatchSelection = (packages, hostId, { windows }) => {
	const names = [];
	const packageMeta = {};
	let appStore = false;
	for (const pkg of packages || []) {
		const row = pkg.packageHosts?.find((h) => h.hostId === hostId);
		if (windows) {
			const info = windowsPatchInfo(row || { needsUpdate: true });
			if (!info.patchable) continue;
			packageMeta[pkg.name] = {
				source: info.source,
				featureUpgrade: info.featureUpgrade,
			};
		}
		if (macRowSource(pkg, row) === "app-store") appStore = true;
		names.push(pkg.name);
	}
	return { names, packageMeta: windows ? packageMeta : undefined, appStore };
};

export const securityDisabledReason = ({
	connected,
	pacman,
	reported,
	selectable,
	loading,
	windows,
	failed,
}) => {
	if (!connected) return OFFLINE_REASON;
	if (pacman && reported > 0) return PACMAN_SELECTED_PATCH_UNSUPPORTED;
	if (reported === 0) return "No security updates are pending on this host.";
	if (loading) return null;
	if (failed) return "Could not load this host's security updates.";
	if (selectable === 0)
		return windows
			? "None of the pending security updates can be patched by PatchMon on this host."
			: "No security updates are pending on this host.";
	return null;
};

export const UP_TO_DATE_WITH_PATCH_ALL =
	"This host is up to date with Patch all.";

export const patchAllDisabledReason = ({ connected, outdated, plan }) => {
	if (!connected) return OFFLINE_REASON;
	if (outdated === 0) return "No updates are pending on this host.";
	if (onlyLeftOut(plan)) return UP_TO_DATE_WITH_PATCH_ALL;
	return null;
};

const HostPatchActions = ({
	host,
	hostId,
	connected,
	onPatchAll,
	onPatchSuccess,
	compact = false,
	canViewPackages = false,
}) => {
	const queryClient = useQueryClient();
	const [selection, setSelection] = useState(null);
	const [wizardOpen, setWizardOpen] = useState(false);
	const [loading, setLoading] = useState(false);
	const [failed, setFailed] = useState(false);
	const reasonsId = useId();
	const windows = hostIsWindows(host);
	const pacman = isPacmanHost(host);
	const reported = host?.stats?.security_updates || 0;
	const outdated = host?.stats?.outdated_packages || 0;
	const plan = host?.patch_all;
	const selectable = selection ? selection.names.length : reported;

	// biome-ignore lint/correctness/useExhaustiveDependencies: reset when the host or its reported count changes
	useEffect(() => {
		setSelection(null);
		setFailed(false);
	}, [hostId, reported]);

	const securityReason = securityDisabledReason({
		connected,
		pacman,
		reported,
		selectable,
		loading,
		windows,
		failed,
	});
	const securityDisabled = loading || (!!securityReason && !failed);
	const patchAllReason = patchAllDisabledReason({ connected, outdated, plan });
	const reasons = [...new Set([securityReason, patchAllReason])].filter(
		Boolean,
	);

	const openSecurityWizard = async () => {
		setLoading(true);
		setFailed(false);
		try {
			const packages = await queryClient.fetchQuery({
				queryKey: hostSecurityPackagesKey(hostId),
				queryFn: () => fetchHostSecurityPackages(hostId),
				staleTime: 30 * 1000,
			});
			const next = securityPatchSelection(packages, hostId, { windows });
			setSelection(next);
			if (next.names.length > 0) setWizardOpen(true);
		} catch {
			setFailed(true);
		} finally {
			setLoading(false);
		}
	};

	const securityButton = (
		<button
			type="button"
			onClick={openSecurityWizard}
			disabled={securityDisabled}
			aria-describedby={securityReason ? reasonsId : undefined}
			title={compact ? securityReason || undefined : undefined}
			className={`${compact ? "btn-outline text-sm" : "btn-primary"} flex items-center justify-center gap-2 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed`}
		>
			{loading ? (
				<RefreshCw className="h-4 w-4 animate-spin" />
			) : (
				<Shield className="h-4 w-4" />
			)}
			{`Patch security updates (${selectable})`}
		</button>
	);
	const wizard = wizardOpen && selection && (
		<PatchWizard
			isOpen={wizardOpen}
			onClose={() => setWizardOpen(false)}
			mode="trigger"
			patchType="patch_package"
			packageNames={selection.names}
			lockHosts
			presetHosts={[
				{
					id: hostId,
					friendly_name: host?.friendly_name,
					hostname: host?.hostname,
					os_type: host?.os_type || host?.expected_platform,
				},
			]}
			packageMeta={selection.packageMeta}
			notice={selection.appStore ? APP_STORE_PATCH_NOTE : undefined}
			onSuccess={(mode, info) => {
				setWizardOpen(false);
				setSelection(null);
				queryClient.removeQueries({
					queryKey: hostSecurityPackagesKey(hostId),
				});
				onPatchSuccess?.(mode, info);
			}}
		/>
	);

	if (compact) {
		return (
			<>
				{securityButton}
				{securityReason && (
					<span id={reasonsId} className="sr-only">
						{securityReason}
					</span>
				)}
				{wizard}
			</>
		);
	}

	return (
		<div className="card p-4">
			<div className="flex flex-col gap-3 md:flex-row md:items-center md:justify-between">
				<div className="min-w-0">
					<h3 className="text-sm font-medium text-secondary-900 dark:text-white">
						Pending updates
					</h3>
					<p className="text-sm text-secondary-600 dark:text-secondary-300 mt-1">
						{`${reported} security, ${outdated} in total`}
					</p>
				</div>
				<div className="flex flex-col gap-2 sm:flex-row">
					{securityButton}
					<button
						type="button"
						onClick={onPatchAll}
						disabled={!!patchAllReason}
						aria-describedby={patchAllReason ? reasonsId : undefined}
						className="btn-outline flex items-center justify-center gap-2 min-h-[44px] md:min-h-0 disabled:opacity-50 disabled:cursor-not-allowed"
					>
						<Wrench className="h-4 w-4" />
						{`Patch all updates (${plan ? patchAllCount(plan) : outdated})`}
					</button>
				</div>
			</div>
			{reasons.length > 0 && (
				<p
					id={reasonsId}
					className="text-sm text-secondary-500 dark:text-secondary-400 mt-3"
				>
					{reasons.join(" ")}
				</p>
			)}
			<PatchAllLeftOut
				leftOut={plan?.left_out}
				hostId={hostId}
				canChoose={canViewPackages}
				className="mt-3"
			/>
			{wizard}
		</div>
	);
};

export default HostPatchActions;
