import { packagesAPI } from "../../../utils/api";
import { isMacOSHost } from "../../../utils/hostPlatform";
import { isPacmanHost } from "../../../utils/patchSupport";
import { isProxmox } from "../../../utils/proxmox";
import { rebootAvailability } from "../../../utils/rebootApi";
import {
	dryRunPackageLimit,
	hostOsType,
	isWindowsOs,
	windowsPatchAllSummary,
	windowsPatchInfo,
} from "../../../utils/windowsPatching";
import { REBOOT_BLOCKED } from "./clientActions";

export const MAX_PACKAGES = 100;

export const isWindowsHost = (host) => isWindowsOs(hostOsType(host));

export const pendingPackages = (host) =>
	(host.host_packages ?? [])
		.filter((row) => row.needs_update && row.packages?.name)
		.map((row) => ({
			name: row.packages.name,
			current: row.current_version,
			available: row.available_version,
			security: row.is_security_update,
		}));

// The host page does not say which Windows updates can be installed on their own; the package list does.
export const windowsPackagesQuery = (hostId) => ({
	queryKey: ["host", hostId, "client", "windows-packages"],
	queryFn: () =>
		packagesAPI
			.getAll({ host: hostId, needsUpdate: "true", limit: 500 })
			.then((res) =>
				(res.data?.packages ?? []).flatMap(({ name, packageHosts }) =>
					(packageHosts ?? [])
						.filter(
							(row) => row.hostId === hostId && windowsPatchInfo(row).patchable,
						)
						.map((row) => ({
							name,
							current: row.currentVersion,
							available: row.availableVersion,
							security: row.isSecurityUpdate,
						})),
				),
			),
});

export const patchSupport = (host) => {
	const os = hostOsType(host);
	const windows = isWindowsHost(host);
	return {
		canChoose: !isPacmanHost(host),
		canCheckAll: windows || isMacOSHost(host),
		checkLimit: dryRunPackageLimit(os),
		allHint: windows ? windowsPatchAllSummary() : null,
		removalHint: isProxmox(os)
			? "This is a Proxmox host, so a full upgrade can also remove packages. Which ones is not known until the patch starts."
			: null,
		partialHint: isProxmox(os)
			? "Installing only some updates can leave a Proxmox host partly upgraded."
			: null,
	};
};

export const restartBlocked = (host, canReboot) => {
	const { available, reason } = rebootAvailability(host, { canReboot });
	if (!canReboot) return REBOOT_BLOCKED.no_permission;
	return available || reason === "offline"
		? null
		: REBOOT_BLOCKED[reason] || null;
};
