import { AlertTriangle, Download, Eye, EyeOff, RefreshCw } from "lucide-react";
import { useId, useState } from "react";
import { useToast } from "../../contexts/ToastContext";
import { autoEnrollmentAPI } from "../../utils/api";
import { blobErrorMessage, saveBlobResponse } from "../../utils/saveBlob";
import { MAC_TOOLS_HINT, MAC_TOOLS_LABEL } from "./macosAgent";
import OptionToggle from "./OptionToggle";

const MacOSProfileDownload = ({
	tokenId,
	tokenName,
	secret,
	restrictions,
	onEditToken,
}) => {
	const toast = useToast();
	const secretInputId = useId();
	const [pastedSecret, setPastedSecret] = useState("");
	const [showSecret, setShowSecret] = useState(false);
	const [isDownloading, setIsDownloading] = useState(false);
	const [lockEnrolment, setLockEnrolment] = useState(true);
	const [installMacTools, setInstallMacTools] = useState(false);
	const effectiveSecret = secret || pastedSecret.trim();
	const isUnrestricted =
		!!restrictions &&
		!restrictions.expires_at &&
		!(restrictions.allowed_ip_ranges?.length > 0);

	const handleDownload = async () => {
		if (!effectiveSecret) return;
		setIsDownloading(true);
		try {
			const response = await autoEnrollmentAPI.downloadMacOSProfile(
				tokenId,
				effectiveSecret,
				lockEnrolment,
				installMacTools,
			);
			const safeName = (tokenName || "auto-enrolment")
				.replace(/[^A-Za-z0-9._-]+/g, "-")
				.replace(/^-+|-+$/g, "");
			const filename = saveBlobResponse(
				response,
				`PatchMon-${safeName || "auto-enrolment"}.mobileconfig`,
				true,
			);
			toast.success(`Downloaded ${filename}`);
			setPastedSecret("");
		} catch (err) {
			toast.error(
				await blobErrorMessage(err, "Failed to download the macOS profile"),
			);
		} finally {
			setIsDownloading(false);
		}
	};

	return (
		<div className="space-y-2">
			<p className="text-xs text-secondary-600 dark:text-white">
				Deploy this configuration profile from your MDM (Jamf, Intune, Kandji
				and similar) together with PatchMonAgent.pkg. Macs enrol themselves with
				this token on first start.
			</p>
			<div className="flex gap-2 p-3 rounded-md bg-warning-50 dark:bg-warning-900/20 border border-warning-200 dark:border-warning-700">
				<AlertTriangle className="h-4 w-4 flex-shrink-0 mt-0.5 text-warning-600 dark:text-warning-400" />
				<div className="text-xs text-warning-800 dark:text-warning-200 space-y-2">
					<p>
						The profile contains the token secret, and any local user on a Mac
						that receives it can read it. Someone with the secret can enrol
						extra hosts, up to this token's limits.
					</p>
					{isUnrestricted && (
						<p className="font-medium">
							This token has no expiry date and no allowed IP ranges. Use a
							dedicated macOS token with a low hosts-per-day limit, an expiry
							date and allowed IP ranges set.
							{onEditToken && (
								<>
									{" "}
									<button
										type="button"
										onClick={onEditToken}
										className="underline hover:no-underline"
									>
										Edit this token
									</button>
								</>
							)}
						</p>
					)}
				</div>
			</div>
			{!secret && (
				<div>
					<label
						htmlFor={secretInputId}
						className="block text-xs font-medium text-secondary-700 dark:text-white mb-1"
					>
						Token secret
					</label>
					<div className="flex items-center gap-2">
						<input
							id={secretInputId}
							type={showSecret ? "text" : "password"}
							value={pastedSecret}
							onChange={(e) => setPastedSecret(e.target.value)}
							autoComplete="off"
							placeholder="Paste the secret shown when the token was created"
							className="input flex-1 min-w-0 font-mono min-h-[44px]"
						/>
						<button
							type="button"
							onClick={() => setShowSecret(!showSecret)}
							className="btn-outline p-2 flex-shrink-0 min-h-[44px] min-w-[44px]"
							aria-label={showSecret ? "Hide secret" : "Show secret"}
						>
							{showSecret ? (
								<EyeOff className="h-4 w-4" />
							) : (
								<Eye className="h-4 w-4" />
							)}
						</button>
					</div>
				</div>
			)}
			<OptionToggle
				checked={lockEnrolment}
				onChange={setLockEnrolment}
				label="Lock enrolment"
				hint="Stops local administrators re-enrolling or uninstalling the agent until the profile is removed via MDM."
			/>
			<OptionToggle
				checked={installMacTools}
				onChange={setInstallMacTools}
				label={MAC_TOOLS_LABEL}
				hint={MAC_TOOLS_HINT}
			/>
			<button
				type="button"
				onClick={handleDownload}
				disabled={!effectiveSecret || isDownloading}
				className="btn-outline flex items-center justify-center gap-2 w-full sm:w-auto min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
			>
				{isDownloading ? (
					<RefreshCw className="h-4 w-4 animate-spin" />
				) : (
					<Download className="h-4 w-4" />
				)}
				Download macOS profile
			</button>
		</div>
	);
};

export default MacOSProfileDownload;
