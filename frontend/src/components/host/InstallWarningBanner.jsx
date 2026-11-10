import { ShieldAlert } from "lucide-react";

export const installWarningText = (host) =>
	typeof host?.install_warning === "string" ? host.install_warning.trim() : "";

const InstallWarningBanner = ({ host }) => {
	const warning = installWarningText(host);
	if (!warning) return null;

	return (
		<div
			role="alert"
			className="mb-4 p-3 sm:p-4 bg-warning-50 dark:bg-warning-900/20 border border-warning-300 dark:border-warning-600 rounded-lg"
		>
			<div className="flex items-start gap-2">
				<ShieldAlert className="h-5 w-5 text-warning-600 dark:text-warning-400 flex-shrink-0 mt-0.5" />
				<div className="min-w-0">
					<p className="text-sm font-medium text-warning-800 dark:text-warning-200">
						Agent installation is not secure
					</p>
					<p className="text-sm text-warning-700 dark:text-warning-300 mt-1 [overflow-wrap:anywhere]">
						{warning}
					</p>
				</div>
			</div>
		</div>
	);
};

export default InstallWarningBanner;
