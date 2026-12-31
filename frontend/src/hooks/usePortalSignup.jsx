import { useCallback, useEffect, useRef, useState } from "react";
import { useConfirm } from "../contexts/ConfirmContext";
import { useSettings } from "../contexts/SettingsContext";
import { checkLicenceReach, ONLY_WAY, reachText } from "../utils/licenceReach";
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
		"You can carry on in the portal now, but the licence can't be installed on this server until this works.",
	];
	if (state !== "failing") {
		lines.push(
			status?.offline_files
				? "If this server has to stay offline, use an offline licence file: Settings › Licence › Apply licence › Offline file."
				: ONLY_WAY,
		);
	}
	return {
		title: text.title,
		subtitle: null,
		message: lines.map((line) => (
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
				const warning = leaveOptions(await checkLicenceReach(), status);
				if (!mounted.current) return;
				setChecking(null);
				if (warning && !(await confirm(warning))) return;
				if (!mounted.current) return;
				onLeave?.();
				startSignup(
					portalBaseURL(settings),
					status?.install?.install_id,
					installUsage(status),
					{ fromWizard },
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
