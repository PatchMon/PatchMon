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

export const pendingPackages = (host) => {
	const windows = isWindowsOs(hostOsType(host));
	return (host.host_packages ?? []).filter(
		(row) =>
			row.needs_update &&
			row.packages?.name &&
			(!windows || windowsPatchInfo(row).patchable),
	);
};

export const patchSupport = (host) => {
	const os = hostOsType(host);
	const windows = isWindowsOs(os);
	return {
		canChoose: !isPacmanHost(host) && pendingPackages(host).length > 0,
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
