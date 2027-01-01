import { useCallback, useEffect, useRef, useState } from "react";
import { useConfirm } from "../contexts/ConfirmContext";
import { useSettings } from "../contexts/SettingsContext";
import {
	checkLicenceReach,
	cveAlsoText,
	isReachBlocked,
	OFFLINE_FREE,
	ONLY_WAY,
	offlineCveText,
	reachText,
} from "../utils/licenceReach";
import {
	installUsage,
	portalBaseURL,
	startSignup,
} from "../utils/licenceSignup";

export const leaveOptions = (state, status) => {
	const text = reachText(state, status);
	if (!text) return null;
	const lines = [
		text.reason,
		text.todo,
		isReachBlocked(state) && cveAlsoText(status),
		"You can carry on in the portal now, but the licence can't be installed on this server until this works.",
	];
	if (isReachBlocked(state)) {
		lines.push(
			status?.offline_files
				? [
						"If this server has to stay offline, you can ask for an offline licence file under Settings › Licence › Apply licence › Offline file.",
						OFFLINE_FREE,
						offlineCveText(status),
					]
						.filter(Boolean)
						.join(" ")
				: ONLY_WAY,
		);
	}
	return {
		title: text.title,
		subtitle: null,
		message: lines.filter(Boolean).map((line) => (
			<span
				key={line}
				className="mb-3 block text-sm [overflow-wrap:anywhere] last:mb-0"
			>
				{line}
			</span>
		)),
		confirmLabel: "Continue to the portal",
		cancelLabel: "Stay here",
		variant: "primary",
	};
};

export const usePortalSignup = () => {
	const confirm = useConfirm();
	const { settings } = useSettings();
	const [checking, setChecking] = useState(null);
	const running = useRef(false);
	const mounted = useRef(true);
	useEffect(() => {
		mounted.current = true;
		return () => {
			mounted.current = false;
		};
	}, []);

	const signup = useCallback(
		async (status, label, { fromWizard = false, onLeave } = {}) => {
			if (running.current) return;
			running.current = true;
			setChecking(label);
			try {
				const state = await checkLicenceReach();
				const warning = leaveOptions(state, status);
				if (!mounted.current) return;
				setChecking(null);
				if (warning && !(await confirm(warning))) return;
				if (!mounted.current) return;
				onLeave?.();
				startSignup(
					portalBaseURL(settings),
					status?.install?.install_id,
					installUsage(status),
					{
						fromWizard,
						offline: isReachBlocked(state) && status?.offline_files === true,
					},
				);
			} finally {
				running.current = false;
			}
		},
		[confirm, settings],
	);

	return {
		signup,
		busy: checking !== null,
		text: (label) => (checking === label ? "Checking..." : label),
	};
};
