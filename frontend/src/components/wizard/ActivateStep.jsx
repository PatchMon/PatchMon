import { Gift, RefreshCw, Rocket, ShieldCheck } from "lucide-react";
import { useEffect, useState } from "react";
import { useSettings } from "../../contexts/SettingsContext";
import { licenseAPI } from "../../utils/api";
import {
	installUsage,
	portalBaseURL,
	startSignup,
} from "../../utils/licenceSignup";

export const WIZARD_SIGNUP_KEY = "patchmon.licence.signup_from_wizard";

export const markSignupFromWizard = () => {
	try {
		sessionStorage.setItem(WIZARD_SIGNUP_KEY, "1");
	} catch {}
};

export const takeSignupFromWizard = () => {
	try {
		const from = sessionStorage.getItem(WIZARD_SIGNUP_KEY) === "1";
		sessionStorage.removeItem(WIZARD_SIGNUP_KEY);
		return from;
	} catch {
		return false;
	}
};

const loadLicence = async () => {
	const [status, entitlements] = await Promise.all([
		licenseAPI.getStatus().then((res) => res.data),
		licenseAPI.getEntitlements().then((res) => res.data),
	]);
	return { status, entitlements };
};

export const activateAllowed = ({ status, entitlements }, adminMode) =>
	!adminMode &&
	entitlements?.cloud !== true &&
	status?.managed !== true &&
	status?.state === "unlicensed" &&
	Boolean(status?.install?.install_id);

const Card = ({ icon: Icon, title, children, action, onClick, primary }) => (
	<div className="rounded-lg border border-secondary-200 dark:border-secondary-600 p-4 flex flex-col gap-3">
		<div className="flex items-center gap-2">
			<Icon className="h-5 w-5 text-primary-600 dark:text-primary-400" />
			<h2 className="text-base font-semibold text-secondary-900 dark:text-white">
				{title}
			</h2>
		</div>
		<div className="text-sm text-secondary-600 dark:text-secondary-300 flex-1">
			{children}
		</div>
		<button
			type="button"
			onClick={onClick}
			className={`${primary ? "btn-primary" : "btn-outline"} min-h-[44px] w-full`}
		>
			{action}
		</button>
	</div>
);

const ActivateStep = ({ adminMode, onFinish }) => {
	const { settings } = useSettings();
	const [licence, setLicence] = useState(null);

	useEffect(() => {
		let cancelled = false;
		loadLicence()
			.then((data) => {
				if (cancelled) return;
				if (activateAllowed(data, adminMode)) setLicence(data);
				else onFinish();
			})
			.catch(() => {
				if (!cancelled) onFinish();
			});
		return () => {
			cancelled = true;
		};
	}, [adminMode, onFinish]);

	if (!licence) {
		return (
			<div className="flex justify-center py-12">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}

	const signup = () => {
		markSignupFromWizard();
		onFinish({ leaving: true });
		startSignup(
			portalBaseURL(settings),
			licence.status.install.install_id,
			installUsage(licence.status),
		);
	};

	return (
		<>
			<div className="text-center mb-6">
				<h1 className="text-2xl font-bold text-secondary-900 dark:text-white mb-2">
					Activate PatchMon
				</h1>
				<p className="text-secondary-600 dark:text-secondary-300">
					Choose how to start. You can change this later.
				</p>
			</div>
			<div className="grid gap-3 md:grid-cols-3">
				<Card
					icon={ShieldCheck}
					title="Continue as Community"
					action="Continue as Community"
					onClick={() => onFinish()}
				>
					Unlimited hosts and every core feature. You can manage your licence at
					any time in Settings › Licence.
				</Card>
				<Card
					icon={Gift}
					title="Register free (Community Registered)"
					action="Register free"
					onClick={signup}
					primary
				>
					CVE scanning on 25 hosts and macOS on 25 Macs.
				</Card>
				<Card
					icon={Rocket}
					title="PRO and support"
					action="See PRO options"
					onClick={signup}
				>
					See prices, buy, or try PRO free for 14 days.
				</Card>
			</div>
			<div className="mt-6 text-center">
				<button
					type="button"
					onClick={() => onFinish()}
					className="text-sm text-secondary-600 underline hover:text-secondary-900 dark:text-secondary-300 dark:hover:text-white min-h-[44px]"
				>
					Skip
				</button>
			</div>
		</>
	);
};

export default ActivateStep;
