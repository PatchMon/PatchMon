export const MACOS_PLATFORM = "macos";

export const MACOS_PATCH_ALL_TITLE =
	"Upgrade Homebrew packages and install macOS updates that need no restart on this host. macOS updates that need a restart are report-only";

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
	"App Store updates are applied only when mas is installed and signed in on the Mac. Otherwise, update these apps through the App Store.";

export const isAppStorePackage = (pkg) =>
	[pkg?.category, pkg?.source_repository, pkg?.sourceRepository].some(
		(v) => (v || "").toLowerCase() === "app-store",
	);
