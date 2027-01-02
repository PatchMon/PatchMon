import { useMutation } from "@tanstack/react-query";
import { Download, RefreshCw, Upload } from "lucide-react";
import { useRef, useState } from "react";
import { useToast } from "../../contexts/ToastContext";
import { licenseAPI } from "../../utils/api";
import { OFFLINE_FREE, offlineCveText } from "../../utils/licenceReach";
import { licenseErrorMessage } from "../../utils/license";

export const MAX_LICENCE_FILE_BYTES = 16 * 1024;
const REQUEST_FILE_NAME = "patchmon-licence-request.json";

const readFileText = (file) =>
	typeof file.text === "function"
		? file.text()
		: new Promise((resolve, reject) => {
				const reader = new FileReader();
				reader.onload = () => resolve(String(reader.result ?? ""));
				reader.onerror = () => reject(reader.error);
				reader.readAsText(file);
			});

const blobErrorMessage = async (error, fallback) => {
	const data = error?.response?.data;
	if (data instanceof Blob) {
		try {
			const parsed = JSON.parse(await data.text());
			return licenseErrorMessage({ response: { data: parsed } }, fallback);
		} catch {
			return fallback;
		}
	}
	return licenseErrorMessage(error, fallback);
};

const fileNameFrom = (disposition) => {
	const match = /filename="?([^";]+)"?/i.exec(disposition || "");
	return match?.[1] || REQUEST_FILE_NAME;
};

const BUTTON =
	"flex items-center gap-2 min-h-[44px] w-fit disabled:opacity-50 disabled:cursor-not-allowed";

const OfflineLicenceSteps = ({
	status,
	portalHref,
	registered,
	onInstalled,
}) => {
	const toast = useToast();
	const actions = status.actions ?? {};
	const cveText = offlineCveText(status);
	const [downloading, setDownloading] = useState(false);
	const fileRef = useRef(null);

	const upload = useMutation({
		mutationFn: (text) => licenseAPI.upload(text),
		onSuccess: () => {
			toast.success("Licence file installed");
			onInstalled();
		},
		onError: (error) =>
			toast.error(
				licenseErrorMessage(error, "Could not install the licence file"),
			),
	});

	const handleFile = async (event) => {
		const file = event.target.files?.[0];
		event.target.value = "";
		if (!file) return;
		if (file.size > MAX_LICENCE_FILE_BYTES) {
			toast.error("That file is too large to be a licence (over 16 KiB).");
			return;
		}
		try {
			const text = await readFileText(file);
			upload.mutate(text);
		} catch {
			toast.error("Could not read that file");
		}
	};

	const handleDownload = async () => {
		setDownloading(true);
		try {
			const res = await licenseAPI.downloadRequestFile();
			const url = URL.createObjectURL(res.data);
			const a = document.createElement("a");
			a.href = url;
			a.download = fileNameFrom(res.headers?.["content-disposition"]);
			document.body.appendChild(a);
			a.click();
			document.body.removeChild(a);
			URL.revokeObjectURL(url);
		} catch (error) {
			toast.error(
				await blobErrorMessage(error, "Could not download the request file"),
			);
		} finally {
			setDownloading(false);
		}
	};

	const steps = [
		actions.request_file && (
			<button
				key="request"
				type="button"
				onClick={handleDownload}
				disabled={downloading}
				className={`btn-outline ${BUTTON}`}
			>
				{downloading ? (
					<RefreshCw className="h-4 w-4 animate-spin" />
				) : (
					<Download className="h-4 w-4" />
				)}
				Download licence request
			</button>
		),
		actions.request_file && (
			<span key="portal" className="min-w-0">
				From any computer with internet access, upload it on{" "}
				<a
					href={portalHref}
					target="_blank"
					rel="noopener noreferrer"
					className="text-primary-600 underline hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300"
				>
					this server's page in the PatchMon portal
					<span className="sr-only"> (opens in a new tab)</span>
				</a>
				.{!registered && " If the server isn't registered yet, do that first."}{" "}
				We sign each file by hand and email you when it's ready.
			</span>
		),
		actions.upload && (
			<button
				key="upload"
				type="button"
				onClick={() => fileRef.current?.click()}
				disabled={upload.isPending}
				className={`btn-primary ${BUTTON}`}
			>
				{upload.isPending ? (
					<RefreshCw className="h-4 w-4 animate-spin" />
				) : (
					<Upload className="h-4 w-4" />
				)}
				{upload.isPending ? "Uploading..." : "Upload licence file"}
			</button>
		),
		status.source === "env_file" && (
			<span key="env" className="min-w-0">
				Your server operator replaces the file that PATCHMON_LICENSE_FILE names.
			</span>
		),
	].filter(Boolean);

	return (
		<div className="flex flex-col gap-3">
			<ol className="flex flex-col gap-3 text-sm text-secondary-700 dark:text-secondary-200">
				{steps.map((step, index) => (
					<li key={step.key} className="flex items-baseline gap-2">
						<span>{index + 1}.</span>
						{step}
					</li>
				))}
			</ol>
			<input
				ref={fileRef}
				type="file"
				accept=".pmlic,application/json,text/plain"
				onChange={handleFile}
				className="hidden"
				data-testid="licence-file-input"
			/>
			<div className="flex flex-col gap-2 text-xs text-secondary-500 [overflow-wrap:anywhere] dark:text-secondary-400">
				<p>
					With an offline file the server never contacts the licence service. A
					file normally lasts 365 days. {OFFLINE_FREE}
				</p>
				{cveText && <p>{cveText}</p>}
			</div>
		</div>
	);
};

export default OfflineLicenceSteps;
