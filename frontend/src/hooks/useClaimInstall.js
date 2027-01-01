import { useCallback, useEffect, useRef, useState } from "react";
import { useConfirm } from "../contexts/ConfirmContext";
import { useToast } from "../contexts/ToastContext";
import { licenseAPI } from "../utils/api";
import { formatLicenceDate } from "../utils/licenceDisplay";
import { licenseErrorMessage } from "../utils/license";

export const claimConfirmOptions = (info, status) => {
	const plan =
		info?.plan_label ||
		(info?.plan_key === "custom" ? "Custom" : info?.plan_key);
	const licensee = info?.licensee;
	const current = status?.licence;
	const held = current && status?.source && status.source !== "none";
	const currentText = held
		? [current.label || current.plan, current.customer]
				.filter(Boolean)
				.join(", ")
		: "";
	return {
		title:
			plan && licensee
				? `Install the ${plan} licence for ${licensee}?`
				: "Install the licence from the PatchMon portal?",
		subtitle: null,
		message: [
			info?.licence_id_hint && `Licence ending ${info.licence_id_hint}.`,
			info?.plan_key !== "community" &&
				formatLicenceDate(info?.term_end) &&
				`Term ends ${formatLicenceDate(info.term_end)}.`,
			"Only continue if you started this from the PatchMon portal just now.",
		]
			.filter(Boolean)
			.join(" "),
		warning: held
			? currentText
				? `This replaces your current licence (${currentText}).`
				: "This replaces your current licence."
			: undefined,
		confirmLabel: "Install",
		cancelLabel: "Cancel",
		variant: "primary",
	};
};

const CANCELLED = { result: "cancelled" };
const LEFT = { result: "left" };

const failed = (error, fallback) => ({
	result: "failed",
	error,
	message: licenseErrorMessage(error, fallback),
});

export const useClaimInstall = (status, onInstalled) => {
	const toast = useToast();
	const confirm = useConfirm();
	const [step, setStep] = useState(null);
	const mounted = useRef(true);
	useEffect(() => {
		mounted.current = true;
		return () => {
			mounted.current = false;
		};
	}, []);
	const latest = useRef({});
	latest.current = { status, onInstalled };

	const install = useCallback(
		async ({ code, entered = false, trusted = false }) => {
			try {
				if (!trusted) {
					setStep("inspecting");
					let info;
					try {
						info = (await licenseAPI.inspectClaim(code, entered)).data;
					} catch (error) {
						return mounted.current
							? failed(error, "Could not check the licence")
							: LEFT;
					}
					if (!mounted.current) return LEFT;
					setStep(null);
					if (
						!(await confirm(claimConfirmOptions(info, latest.current.status)))
					) {
						return CANCELLED;
					}
				}
				setStep("installing");
				try {
					await licenseAPI.redeemClaim(code, entered);
				} catch (error) {
					return failed(error, "Could not install the licence");
				}
				toast.success("Licence installed");
				latest.current.onInstalled();
				return { result: "installed" };
			} finally {
				if (mounted.current) setStep(null);
			}
		},
		[toast, confirm],
	);

	return {
		install,
		inspecting: step === "inspecting",
		installing: step === "installing",
		busy: step !== null,
	};
};
