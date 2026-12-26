export const PROFILE_TYPE_OPENSCAP = "openscap";
export const PROFILE_TYPE_DOCKER_BENCH = "docker-bench";
export const PROFILE_TYPE_MSCP = "mscp";
export const PROFILE_TYPE_WINDOWS = "windows-baseline";

export const PROFILE_TYPES = [
	PROFILE_TYPE_OPENSCAP,
	PROFILE_TYPE_DOCKER_BENCH,
	PROFILE_TYPE_MSCP,
	PROFILE_TYPE_WINDOWS,
];

export const PLATFORM_PROFILE_TYPES = [PROFILE_TYPE_MSCP, PROFILE_TYPE_WINDOWS];

export const PROFILE_TYPE_LABELS = {
	[PROFILE_TYPE_OPENSCAP]: "OpenSCAP",
	[PROFILE_TYPE_DOCKER_BENCH]: "Docker Bench",
	[PROFILE_TYPE_MSCP]: "mSCP (macOS)",
	[PROFILE_TYPE_WINDOWS]: "Windows baseline",
};

export const MSCP_SCANNER_LABEL = "macOS benchmark (NIST mSCP)";

export const WINDOWS_SCANNER_LABEL =
	"Microsoft security baseline (Windows Server)";

export const MSCP_WARN_FINDING =
	"On, but not enforced by a configuration profile";

export const MSCP_REPORT_ONLY_NOTE =
	"macOS (mSCP) results are report-only. Apply fixes with a configuration profile or on the Mac itself.";

export const WINDOWS_REPORT_ONLY_NOTE =
	"Windows results are report-only. Change the setting in Group Policy or on the server itself.";

const REPORT_ONLY_NOTES = {
	[PROFILE_TYPE_MSCP]: MSCP_REPORT_ONLY_NOTE,
	[PROFILE_TYPE_WINDOWS]: WINDOWS_REPORT_ONLY_NOTE,
};

export const WINDOWS_FALLBACK_PROFILES = [
	{
		id: "ms_azure_server",
		name: "Microsoft Azure security baseline (Windows Server)",
	},
];

export const windowsScannerNotice = (setupStatus) => {
	if (!setupStatus?.status) return null;
	const baseline = setupStatus.components?.[PROFILE_TYPE_WINDOWS];
	if (baseline === "ready") return null;
	if (baseline)
		return (
			setupStatus.message || "There is no security baseline for this system."
		);
	return "This agent cannot scan Windows yet. Update the agent to check this server against Microsoft's security baseline.";
};

export const MSCP_FALLBACK_PROFILES = [
	{ id: "cis_lvl1", name: "CIS Level 1 (via NIST mSCP mapping)" },
	{ id: "cis_lvl2", name: "CIS Level 2 (via NIST mSCP mapping)" },
	{ id: "800-53r5_moderate", name: "NIST 800-53r5 Moderate" },
];

const own = (map, key) => (Object.hasOwn(map, key) ? map[key] : undefined);

export const profileTypeLabel = (type, fallback = "OpenSCAP") =>
	own(PROFILE_TYPE_LABELS, type) || type || fallback;

const PROFILE_TYPE_BADGE_CLASSES = {
	[PROFILE_TYPE_OPENSCAP]:
		"bg-green-100 text-green-800 dark:bg-green-900/30 dark:text-green-300",
	[PROFILE_TYPE_DOCKER_BENCH]:
		"bg-blue-100 text-blue-800 dark:bg-blue-900/30 dark:text-blue-300",
	[PROFILE_TYPE_MSCP]:
		"bg-purple-100 text-purple-800 dark:bg-purple-900/30 dark:text-purple-300",
	[PROFILE_TYPE_WINDOWS]:
		"bg-cyan-100 text-cyan-800 dark:bg-cyan-900/30 dark:text-cyan-300",
};

export const profileTypeBadgeClass = (type) =>
	own(PROFILE_TYPE_BADGE_CLASSES, type) ||
	PROFILE_TYPE_BADGE_CLASSES[PROFILE_TYPE_OPENSCAP];

export const reportOnlyNote = (type) => own(REPORT_ONLY_NOTES, type);

export const complianceProfileKey = (p) => p.xccdf_id || p.id;

const DEFAULT_SCAN_PROFILE =
	/(^|_)cis_(level1_server|server_l1)$|^level1_server$|^cis_lvl1$/;

export const pickComplianceProfile = (profiles, preferred = []) => {
	for (const want of preferred) {
		if (!want) continue;
		if (want === "all") return "all";
		const hit = profiles.find(
			(p) => complianceProfileKey(p) === want || p.id === want,
		);
		if (hit) return complianceProfileKey(hit);
	}
	const fallback =
		profiles.find((p) => DEFAULT_SCAN_PROFILE.test(complianceProfileKey(p))) ||
		profiles.find((p) => DEFAULT_SCAN_PROFILE.test(p.id || "")) ||
		profiles[0];
	return fallback ? complianceProfileKey(fallback) : "all";
};

const storedProfileKey = (hostId) => `compliance-profile:${hostId}`;

export const readStoredComplianceProfile = (hostId) => {
	try {
		return localStorage.getItem(storedProfileKey(hostId)) || "";
	} catch {
		return "";
	}
};

export const storeComplianceProfile = (hostId, profileId) => {
	try {
		localStorage.setItem(storedProfileKey(hostId), profileId);
	} catch {}
};
