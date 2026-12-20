export const MACOS_PLATFORM = "macos";

export const MACOS_PATCH_ALL_TITLE =
	"Upgrade Homebrew packages and install macOS updates that need no reboot on this host. macOS updates that need a reboot install from System Settings or your MDM";

export const MACOS_ENROLMENT_CODE_TTL_MS = 5 * 60 * 1000;

const isMacOSName = (value) => {
	const v = (value || "").toLowerCase();
	return v.includes("darwin") || v.includes("macos") || v.includes("mac os");
};

export const isMacOSHost = (host) =>
	!!host &&
	(isMacOSName(host.expected_platform) ||
		isMacOSName(host.os_type) ||
		(host.package_manager || "").toLowerCase() === "macos");

export const enrolmentDeepLink = (code) =>
	`patchmon-agent://enrol?code=${encodeURIComponent(code)}`;

export const formatCountdown = (ms) => {
	const total = Math.max(0, Math.ceil(ms / 1000));
	const minutes = Math.floor(total / 60);
	const seconds = total % 60;
	return `${minutes}:${String(seconds).padStart(2, "0")}`;
};

const filenameFromDisposition = (header) => {
	if (!header) return null;
	const match = /filename\*?=(?:UTF-8'')?"?([^";]+)"?/i.exec(header);
	return match ? decodeURIComponent(match[1]) : null;
};

export const saveBlobResponse = (response, fallbackName, forceName = false) => {
	const filename =
		(!forceName &&
			filenameFromDisposition(response.headers?.["content-disposition"])) ||
		fallbackName;
	const url = window.URL.createObjectURL(new Blob([response.data]));
	const a = document.createElement("a");
	a.href = url;
	a.download = filename;
	document.body.appendChild(a);
	a.click();
	a.remove();
	window.URL.revokeObjectURL(url);
	return filename;
};

export const blobErrorMessage = async (err, fallback) => {
	const data = err?.response?.data;
	if (data instanceof Blob) {
		try {
			const parsed = JSON.parse(await data.text());
			if (parsed?.error) return parsed.error;
		} catch {}
	} else if (data?.error) {
		return data.error;
	}
	return fallback;
};

export const copyText = async (text) => {
	if (navigator.clipboard && window.isSecureContext) {
		try {
			await navigator.clipboard.writeText(text);
			return true;
		} catch {}
	}
	const ta = document.createElement("textarea");
	ta.value = text;
	ta.style.position = "fixed";
	ta.style.left = "-999999px";
	document.body.appendChild(ta);
	ta.focus();
	ta.select();
	let ok = false;
	try {
		ok = document.execCommand("copy");
	} catch {
		ok = false;
	}
	document.body.removeChild(ta);
	return ok;
};

export const APP_STORE_PATCH_NOTE =
	"App Store updates are applied only when the PatchMon Agent package is installed and an administrator is logged in at the Mac and signed in to the App Store. Otherwise, update these apps through the App Store.";

export const MAC_PACKAGE_SOURCE_LABELS = {
	"app-store": "App Store",
	formula: "Homebrew",
	cask: "Homebrew cask",
	"macos-update": "macOS update",
};

export const macPackageSource = (pkg) => {
	const category = (pkg?.category || "").toLowerCase();
	return Object.hasOwn(MAC_PACKAGE_SOURCE_LABELS, category) ? category : null;
};

export const packageCategoryLabel = (category) =>
	MAC_PACKAGE_SOURCE_LABELS[(category || "").toLowerCase()] || category;

export const POSSIBLE_APP_STORE_UPDATE_TOOLTIP =
	"Apple's catalogue may list the iPhone/iPad version for this app; check the App Store.";

export const isMacHostRow = (row) =>
	!!row &&
	isMacOSHost({
		os_type: row.osType ?? row.os_type ?? row.hosts?.os_type,
	});

export const macRowSource = (_pkg, row) =>
	isMacHostRow(row) ? macPackageSource(row) : null;

export const firstMacHostRow = (rows) => (rows || []).find(isMacHostRow);

export const onlyMacHostRow = (rows) =>
	Array.isArray(rows) && rows.length > 0 && rows.every(isMacHostRow)
		? rows[0]
		: undefined;

export const possibleAppStoreUpdate = (pkg, hostRow) => {
	if (macRowSource(pkg, hostRow) !== "app-store") return null;
	const available = hostRow.availableVersion ?? hostRow.available_version;
	const current = hostRow.currentVersion ?? hostRow.current_version;
	const needsUpdate = hostRow.needsUpdate ?? hostRow.needs_update;
	if (needsUpdate || !available || available === current) return null;
	return available;
};

export const SELF_UPDATING_TOOLTIP =
	"This app updates itself; PatchMon doesn't count it as outdated or patch it.";

export const safeHomepage = (url) => {
	if (typeof url !== "string" || !url) return null;
	try {
		const parsed = new URL(url);
		return parsed.protocol === "http:" || parsed.protocol === "https:"
			? parsed.href
			: null;
	} catch {
		return null;
	}
};

const pick = (sources, ...keys) => {
	for (const src of sources) {
		for (const key of keys) {
			if (src && src[key] !== undefined && src[key] !== null) return src[key];
		}
	}
	return undefined;
};

const EMPTY_BREW_METADATA = {
	deprecated: false,
	disabled: false,
	deprecationReason: "",
	autoUpdates: false,
	isDependency: false,
	homepage: null,
};

export const brewMetadata = (pkg, hostRow) => {
	if (!macRowSource(pkg, hostRow)) return EMPTY_BREW_METADATA;
	const sources = [hostRow];
	return {
		deprecated: pick(sources, "deprecated") === true,
		disabled: pick(sources, "disabled") === true,
		deprecationReason:
			pick(sources, "deprecationReason", "deprecation_reason") || "",
		autoUpdates: pick(sources, "autoUpdates", "auto_updates") === true,
		isDependency:
			pick(sources, "installedOnRequest", "installed_on_request") === false,
		homepage: safeHomepage(pick(sources, "homepage")),
	};
};

export const deprecatedOnMacsHint = (pkg) => {
	const count = Number(pkg?.deprecated_host_count ?? pkg?.deprecatedHostCount);
	if (!(count > 0)) return null;
	return `Deprecated on ${count} Mac${count === 1 ? "" : "s"}`;
};

const SKIPPED_LINE = /^PATCHMON: skipped (.+?): (.+)$/;

export const parseSkippedFromOutput = (output) => {
	if (typeof output !== "string" || !output) return [];
	const seen = new Set();
	const skipped = [];
	for (const raw of output.split(/\r?\n/)) {
		const match = SKIPPED_LINE.exec(raw.trim());
		if (!match || seen.has(match[1])) continue;
		seen.add(match[1]);
		skipped.push({ name: match[1], reason: match[2].trim() });
	}
	return skipped;
};

export const isMasSkipReason = (reason) =>
	/\bmas\b|^App Store updates /i.test(reason || "");

export const MAC_TOOLS_LABEL = "Install Homebrew";

export const MAC_TOOLS_HINT =
	"Needed to patch Homebrew packages. Installs Homebrew from its official signed installer, as the Mac's user. App Store updates use the mas included in the PatchMon Agent package.";
