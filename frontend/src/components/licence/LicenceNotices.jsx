import { useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Link, useLocation } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useToast } from "../../contexts/ToastContext";
import { useClientMode } from "../../ee/msp/useClientMode";
import { useInWorkspace } from "../../ee/msp/workspaces/useInWorkspace";
import { licenseStatusQuery } from "../../queries/pageQueries";
import { managerName } from "../../utils/edition";
import { refusedRenewal } from "../../utils/licenceDisplay";
import {
	LICENCE_SETTINGS_PATH,
	LICENSE_MODULE_REQUIRED_EVENT,
	LICENSE_QUERY_KEY,
} from "../../utils/license";

export const MODULE_TOAST_INTERVAL_MS = 60 * 1000;

export const createModuleToastThrottle = (
	intervalMs = MODULE_TOAST_INTERVAL_MS,
) => {
	const last = new Map();
	return (key, now = Date.now()) => {
		const previous = last.get(key);
		if (previous !== undefined && now - previous < intervalMs) return false;
		last.set(key, now);
		return true;
	};
};

const BANNER_DISMISS_KEY = "licence_banner_dismissed";

const readDismissed = () => {
	try {
		return sessionStorage.getItem(BANNER_DISMISS_KEY);
	} catch {
		return null;
	}
};

const writeDismissed = (value) => {
	try {
		sessionStorage.setItem(BANNER_DISMISS_KEY, value);
	} catch {}
};

export const useLicenseModuleRequired = () => {
	const queryClient = useQueryClient();
	const toast = useToast();
	const { canManageLicense, entitlements } = useAuth();
	const clientMode = useClientMode();
	const inWorkspace = useInWorkspace();
	const throttleRef = useRef(null);
	if (!throttleRef.current) throttleRef.current = createModuleToastThrottle();
	const stateRef = useRef({});
	stateRef.current = {
		loaded: Boolean(entitlements),
		canManage: canManageLicense(),
		catalogue: entitlements?.catalogue ?? [],
		manager: managerName(entitlements),
	};

	useEffect(() => {
		const onRequired = (event) => {
			const detail = event.detail ?? {};
			queryClient.invalidateQueries({ queryKey: LICENSE_QUERY_KEY });
			if (clientMode) return;
			if (detail.code !== "module_not_available" || !detail.module) return;
			const { loaded, canManage, catalogue, manager } = stateRef.current;
			if (!loaded || !throttleRef.current(detail.module)) return;
			const label =
				catalogue.find((entry) => entry.key === detail.module)?.label ??
				detail.module;
			const lead =
				detail.state === "read_only"
					? `The ${label} module is read-only.`
					: `This needs the ${label} module.`;
			if (inWorkspace) {
				toast.warning(`${lead} Ask your provider.`);
				return;
			}
			toast.warning(
				canManage && !manager ? (
					<span>
						{lead}{" "}
						<Link to={LICENCE_SETTINGS_PATH} className="underline font-medium">
							Open Licence settings
						</Link>
					</span>
				) : (
					`${lead} Ask ${manager ?? "an administrator"}.`
				),
			);
		};
		window.addEventListener(LICENSE_MODULE_REQUIRED_EVENT, onRequired);
		return () =>
			window.removeEventListener(LICENSE_MODULE_REQUIRED_EVENT, onRequired);
	}, [queryClient, toast, clientMode, inWorkspace]);
};

const REFUSED_NOTICE_PATHS = [
	LICENCE_SETTINGS_PATH,
	"/settings/billing",
	"/settings/support",
];

const useRefusedNoticeShown = (enabled, pathname) => {
	const { data: status, isPending } = useQuery({
		...licenseStatusQuery,
		enabled,
	});
	if (!enabled) return false;
	return (
		isPending ||
		(Boolean(refusedRenewal(status)) &&
			(pathname === LICENCE_SETTINGS_PATH ||
				!status.flags?.includes("clock_rollback")))
	);
};

export const LicenceBanner = () => {
	const { canManageLicense, entitlements } = useAuth();
	const [dismissed, setDismissed] = useState(readDismissed);
	const { pathname } = useLocation();
	const banner = entitlements?.banner;
	const covered = useRefusedNoticeShown(
		canManageLicense() &&
			Boolean(banner?.message) &&
			(["grace", "read_only"].includes(entitlements?.state) ||
				entitlements?.provided === true) &&
			REFUSED_NOTICE_PATHS.includes(pathname),
		pathname,
	);

	if (!canManageLicense() || !banner?.message || covered) return null;
	if (dismissed === banner.message) return null;

	const danger = banner.level === "danger";
	const tone = danger
		? "bg-danger-50 border-danger-200 text-danger-800 dark:bg-danger-900/30 dark:border-danger-700 dark:text-danger-200"
		: "bg-warning-50 border-warning-200 text-warning-800 dark:bg-warning-900/30 dark:border-warning-700 dark:text-warning-200";

	const dismiss = () => {
		writeDismissed(banner.message);
		setDismissed(banner.message);
	};

	return (
		<div
			role={danger ? "alert" : "status"}
			className={`mb-4 flex items-start gap-3 rounded-md border p-3 text-sm ${tone}`}
		>
			<AlertTriangle className="h-5 w-5 flex-shrink-0" />
			<p className="flex-1 min-w-0">
				{banner.message}{" "}
				<Link to={LICENCE_SETTINGS_PATH} className="underline font-medium">
					Open Licence settings
				</Link>
			</p>
			<button
				type="button"
				onClick={dismiss}
				aria-label="Dismiss licence notice"
				className="flex-shrink-0 rounded p-1 min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 flex items-center justify-center hover:bg-black/5 dark:hover:bg-white/10"
			>
				<X className="h-4 w-4" />
			</button>
		</div>
	);
};
