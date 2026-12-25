export const isProxmox = (osType) => /^proxmox\b/i.test(String(osType || ""));

export const isProxmoxVE = (osType) =>
	/^proxmox ve$/i.test(String(osType || "").trim());

export const PROXMOX_VE_REBOOT_WARNING =
	"This is a Proxmox VE host. Rebooting it stops the virtual machines and containers running on it.";

export const proxmoxRebootWarning = (osTypes) => {
	const count = osTypes.filter(isProxmoxVE).length;
	if (count === 0) return null;
	if (osTypes.length === 1) return PROXMOX_VE_REBOOT_WARNING;
	return `${count} of these hosts ${count === 1 ? "is a Proxmox VE host. Rebooting it" : "are Proxmox VE hosts. Rebooting them"} stops the virtual machines and containers running there.`;
};

// Agents older than full upgrade support report Proxmox hosts as Debian.
export const upgradeMethod = (host) => {
	if (isProxmox(host?.os_type)) {
		return `Full upgrade (dist-upgrade), because this is a ${host.os_type} host`;
	}
	if (
		host?.package_manager !== "apt" ||
		/univention/i.test(String(host.os_type || ""))
	) {
		return null;
	}
	return "Standard upgrade. Patch all never removes packages";
};
