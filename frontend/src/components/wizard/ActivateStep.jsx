import { RefreshCw } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { usePortalSignup } from "../../hooks/usePortalSignup";
import { licenseAPI } from "../../utils/api";
import { managerName } from "../../utils/edition";
import PlanComparison from "../licence/PlanComparison";

export {
	takeSignupFromWizard,
	WIZARD_SIGNUP_KEY,
} from "../../utils/licenceSignup";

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
	!managerName(entitlements) &&
	status?.managed !== true &&
	status?.state === "unlicensed" &&
	Boolean(status?.install?.install_id);

const ActivateStep = ({ adminMode, onFinish }) => {
	const portal = usePortalSignup();
	const [licence, setLicence] = useState(null);
	const onFinishRef = useRef(onFinish);
	onFinishRef.current = onFinish;

	useEffect(() => {
		let cancelled = false;
		loadLicence()
			.then((data) => {
				if (cancelled) return;
				if (activateAllowed(data, adminMode)) setLicence(data);
				else onFinishRef.current();
			})
			.catch(() => {
				if (!cancelled) onFinishRef.current();
			});
		return () => {
			cancelled = true;
		};
	}, [adminMode]);

	if (!licence) {
		return (
			<div className="flex justify-center py-12">
				<RefreshCw className="h-8 w-8 animate-spin text-primary-600" />
			</div>
		);
	}

	const signup = (label) => () =>
		portal.signup(licence.status, label, {
			fromWizard: true,
			onLeave: () => onFinish({ leaving: true }),
		});

	return (
		<>
			<div className="text-center mb-6">
				<h1 className="text-2xl font-bold text-secondary-900 dark:text-white mb-2">
					Activate PatchMon
				</h1>
				<p className="text-secondary-600 dark:text-secondary-300">
					Choose how to start. The PatchMon portal shows prices and PRO trials.
				</p>
			</div>
			<PlanComparison
				title="Choose a plan"
				compact
				current="community"
				actions={{
					community: {
						label: "Continue as Community",
						onClick: () => onFinish(),
					},
					registered: {
						label: portal.text("Register free"),
						onClick: signup("Register free"),
						disabled: portal.busy,
						primary: true,
					},
					pro: {
						label: portal.text("See prices"),
						onClick: signup("See prices"),
						disabled: portal.busy,
					},
				}}
			/>
			<p className="mt-4 text-center text-sm text-secondary-600 dark:text-secondary-300">
				You can manage your licence at any time in Settings › Licence.
			</p>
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
