const DEBIAN_HINTS = [
	[/\bproxmox\b/i, "proxmox", "Proxmox"],
	[/\bubuntu\b/i, "ubuntu", "Ubuntu"],
	[/\braspbian\b|\braspberrypi\b/i, "debian", "Raspberry Pi OS"],
	[/\blinuxmint\b/i, "linuxmint", "Linux Mint"],
	[/\bpop-?os\b|\bsystem76\b/i, "pop", "Pop!_OS"],
	[/\bkali\b/i, "kali", "Kali Linux"],
	[/\bdebian\b/i, "debian", "Debian"],
];

const RPM_HINTS = [
	[/\brocky(linux)?\b/i, "rocky", "Rocky Linux"],
	[/\balma(linux)?\b/i, "almalinux", "AlmaLinux"],
	[/\bcentos\b/i, "centos", "CentOS"],
	[/\bfedora\b/i, "fedora", "Fedora"],
	[/\brhel\b|\bredhat\b/i, "rhel", "Red Hat Enterprise Linux"],
	[/\bopensuse\b/i, "opensuse", "openSUSE"],
	[/\bsuse\b|\bsles\b/i, "suse", "SUSE"],
	[/\boracle(linux)?\b/i, "linux", "Oracle Linux"],
];

const PACMAN_HINTS = [[/\bmanjaro\b/i, "manjaro", "Manjaro"]];

const firstHint = (hints, haystack) => {
	for (const [pattern, osType, name] of hints) {
		if (pattern.test(haystack)) return { osType, name };
	}
	return null;
};

export const getRepoOsInfo = (repo) => {
	const repoType = String(repo?.repo_type ?? repo?.repoType ?? "")
		.trim()
		.toLowerCase();
	const haystack = [repo?.url, repo?.distribution, repo?.name]
		.filter(Boolean)
		.join(" ");

	switch (repoType) {
		case "deb":
		case "deb-src": {
			const hint = firstHint(DEBIAN_HINTS, haystack);
			return hint
				? { osType: hint.osType, label: `${hint.name} (${repoType})` }
				: { osType: "debian", label: `Debian family (${repoType})` };
		}
		case "rpm": {
			const hint = firstHint(RPM_HINTS, haystack);
			return hint
				? { osType: hint.osType, label: `${hint.name} (rpm)` }
				: { osType: "linux", label: "RPM-based Linux (rpm)" };
		}
		case "apk":
			return { osType: "alpine", label: "Alpine Linux (apk)" };
		case "pacman": {
			const hint = firstHint(PACMAN_HINTS, haystack);
			return hint
				? { osType: hint.osType, label: `${hint.name} (pacman)` }
				: { osType: "arch", label: "Arch family (pacman)" };
		}
		case "freebsd":
			return { osType: "freebsd", label: "FreeBSD (pkg)" };
		case "windows-update":
		case "wsus":
			return {
				osType: "windows",
				label: `Windows (${repoType === "wsus" ? "WSUS" : "Windows Update"})`,
			};
		default:
			return { osType: null, label: "Unknown platform" };
	}
};
