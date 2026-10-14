import { Download, Eye, EyeOff, RefreshCw } from "lucide-react";
import { useId, useState } from "react";
import { useToast } from "../../contexts/ToastContext";
import { autoEnrollmentAPI } from "../../utils/api";
import { blobErrorMessage, saveBlobResponse } from "../../utils/macosAgent";

const MacOSProfileDownload = ({ tokenId, tokenName, secret }) => {
	const toast = useToast();
	const secretInputId = useId();
	const [pastedSecret, setPastedSecret] = useState("");
	const [showSecret, setShowSecret] = useState(false);
	const [isDownloading, setIsDownloading] = useState(false);
	const effectiveSecret = secret || pastedSecret.trim();

	const handleDownload = async () => {
		if (!effectiveSecret) return;
		setIsDownloading(true);
		try {
			const response = await autoEnrollmentAPI.downloadMacOSProfile(
				tokenId,
				effectiveSecret,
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
				and similar) together with PatchMon Agent.pkg. Macs enrol themselves
				with this token on first start. The profile contains the token secret,
				so treat it as a credential.
			</p>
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
							className="flex-1 min-w-0 px-3 py-2 text-xs md:text-sm border border-secondary-300 dark:border-secondary-600 rounded-md bg-white dark:bg-secondary-900 text-secondary-900 dark:text-white font-mono min-h-[44px] focus:ring-2 focus:ring-primary-500 focus:border-primary-500"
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
