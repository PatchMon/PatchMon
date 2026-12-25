import {
	CheckCircle,
	Clock,
	Copy,
	Download,
	ExternalLink,
	KeyRound,
	RefreshCw,
	RotateCcw,
} from "lucide-react";
import { useEffect, useState } from "react";
import { useToast } from "../../contexts/ToastContext";
import { adminHostsAPI, agentFileAPI } from "../../utils/api";
import { blobErrorMessage, saveBlobResponse } from "../../utils/saveBlob";
import {
	copyText,
	enrolmentDeepLink,
	formatCountdown,
	MACOS_ENROLMENT_CODE_TTL_MS,
} from "./macosAgent";

const PKG_UNAVAILABLE =
	"The macOS installer package is not available on this server yet. Use the Terminal method instead.";

const MacOSPackageInstall = ({ hostId, apiKey, macTools = false }) => {
	const toast = useToast();
	const [isDownloading, setIsDownloading] = useState(false);
	const [enrolment, setEnrolment] = useState(null);
	const [isFetchingCode, setIsFetchingCode] = useState(false);
	const [copied, setCopied] = useState(false);
	const [now, setNow] = useState(Date.now());

	// biome-ignore lint/correctness/useExhaustiveDependencies: a code minted for the other setting must not be reused.
	useEffect(() => {
		setEnrolment(null);
	}, [macTools]);

	useEffect(() => {
		if (!enrolment) return;
		const timer = setInterval(() => setNow(Date.now()), 1000);
		return () => clearInterval(timer);
	}, [enrolment]);

	const remainingMs = enrolment ? enrolment.expiresAt - now : 0;
	const isExpired = !!enrolment && remainingMs <= 0;

	const handleDownload = async () => {
		setIsDownloading(true);
		try {
			const response = await agentFileAPI.downloadMacOSPackage();
			const filename = saveBlobResponse(response, "PatchMonAgent.pkg");
			toast.success(`Downloaded ${filename}`);
		} catch (err) {
			toast.error(
				err?.response?.status === 404
					? PKG_UNAVAILABLE
					: await blobErrorMessage(err, "Failed to download the installer"),
			);
		} finally {
			setIsDownloading(false);
		}
	};

	const fetchCode = async () => {
		setIsFetchingCode(true);
		setCopied(false);
		try {
			const { data } = await adminHostsAPI.getEnrollmentCode(
				hostId,
				apiKey,
				macTools,
			);
			const parsed = data?.expires_at
				? Date.parse(data.expires_at)
				: Number.NaN;
			setEnrolment({
				code: data.code,
				expiresAt: Number.isNaN(parsed)
					? Date.now() + MACOS_ENROLMENT_CODE_TTL_MS
					: parsed,
			});
			setNow(Date.now());
		} catch (err) {
			toast.error(
				err?.response?.data?.error || "Failed to generate an enrolment code",
			);
		} finally {
			setIsFetchingCode(false);
		}
	};

	const handleCopyCode = async () => {
		if (await copyText(enrolment.code)) {
			setCopied(true);
			setTimeout(() => setCopied(false), 2000);
		} else {
			prompt("Copy this enrolment code:", enrolment.code);
		}
	};

	return (
		<div className="space-y-4">
			<div>
				<p className="text-sm text-secondary-700 dark:text-secondary-200 mb-2">
					1. Download the installer and open it on the Mac. The PatchMon Agent
					menu bar app starts when it finishes.
				</p>
				<button
					type="button"
					onClick={handleDownload}
					disabled={isDownloading}
					className="btn-primary w-full flex items-center justify-center gap-2 min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
				>
					{isDownloading ? (
						<RefreshCw className="h-4 w-4 animate-spin" />
					) : (
						<Download className="h-4 w-4" />
					)}
					Download installer (PatchMonAgent.pkg)
				</button>
			</div>

			<div>
				<p className="text-sm text-secondary-700 dark:text-secondary-200 mb-2">
					2. Once installed, enrol the Mac with a one-time code. Codes expire
					after 5 minutes.
				</p>
				{!apiKey ? (
					<p className="text-sm text-warning-700 dark:text-warning-300 bg-warning-50 dark:bg-warning-900/20 border border-warning-200 dark:border-warning-700 rounded-md p-3">
						An enrolment code needs this host's API key, which is only available
						straight after the host is created. Regenerate the credentials to
						get a code.
					</p>
				) : !enrolment ? (
					<button
						type="button"
						onClick={fetchCode}
						disabled={isFetchingCode}
						className="btn-outline w-full flex items-center justify-center gap-2 min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
					>
						{isFetchingCode ? (
							<RefreshCw className="h-4 w-4 animate-spin" />
						) : (
							<KeyRound className="h-4 w-4" />
						)}
						Get enrolment code
					</button>
				) : (
					<div className="space-y-2">
						<textarea
							readOnly
							rows={2}
							value={enrolment.code}
							aria-label="Enrolment code"
							className={`w-full px-3 py-2 border-2 rounded-lg text-xs font-mono break-all resize-none ${
								isExpired
									? "border-warning-300 dark:border-warning-600 bg-warning-50 dark:bg-warning-900/20 text-warning-700 dark:text-warning-300 line-through"
									: "border-secondary-300 dark:border-secondary-600 bg-secondary-50 dark:bg-secondary-900 text-secondary-900 dark:text-white"
							}`}
						/>
						<div
							className={`flex items-center gap-1.5 text-xs ${
								isExpired
									? "text-warning-700 dark:text-warning-300"
									: "text-secondary-500 dark:text-secondary-300"
							}`}
							aria-live="polite"
						>
							<Clock className="h-3.5 w-3.5" />
							{isExpired
								? "Code expired. Generate a new one."
								: `Expires in ${formatCountdown(remainingMs)}`}
						</div>
						{isExpired ? (
							<span className="btn-primary w-full flex items-center justify-center gap-2 min-h-[44px] opacity-50 cursor-not-allowed">
								<ExternalLink className="h-4 w-4" />
								Open in PatchMon Agent
							</span>
						) : (
							<a
								href={enrolmentDeepLink(enrolment.code)}
								className="btn-primary w-full flex items-center justify-center gap-2 min-h-[44px]"
							>
								<ExternalLink className="h-4 w-4" />
								Open in PatchMon Agent
							</a>
						)}
						<div className="grid grid-cols-2 gap-2">
							<button
								type="button"
								onClick={handleCopyCode}
								disabled={isExpired}
								className="btn-outline flex items-center justify-center gap-2 min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
							>
								{copied ? (
									<CheckCircle className="h-4 w-4" />
								) : (
									<Copy className="h-4 w-4" />
								)}
								{copied ? "Copied" : "Copy code"}
							</button>
							<button
								type="button"
								onClick={fetchCode}
								disabled={isFetchingCode}
								className="btn-outline flex items-center justify-center gap-2 min-h-[44px] disabled:opacity-50 disabled:cursor-not-allowed"
							>
								<RotateCcw
									className={`h-4 w-4 ${isFetchingCode ? "animate-spin" : ""}`}
								/>
								Regenerate
							</button>
						</div>
						<p className="text-xs text-secondary-500 dark:text-secondary-300">
							"Open in PatchMon Agent" works when this page is open on the Mac
							itself. Otherwise copy the code and paste it into the app.
						</p>
					</div>
				)}
			</div>
		</div>
	);
};

export default MacOSPackageInstall;
