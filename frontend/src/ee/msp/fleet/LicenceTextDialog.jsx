import { useQuery } from "@tanstack/react-query";
import { FileText, RefreshCw } from "lucide-react";
import FleetDialog, { CancelButton } from "./FleetDialog";
import FleetNotice from "./FleetNotice";
import { ENTERPRISE_LICENCE } from "./legalDocuments";

const LicenceTextDialog = ({ onClose }) => {
	const { load, url } = ENTERPRISE_LICENCE;
	const { data: text, error } = useQuery({
		queryKey: ["fleet", "enterprise-licence"],
		queryFn: () => load(),
		staleTime: Number.POSITIVE_INFINITY,
		retry: false,
	});

	return (
		<FleetDialog
			title="PatchMon Enterprise Licence"
			icon={FileText}
			wide
			onClose={onClose}
			footer={<CancelButton onClick={onClose}>Close</CancelButton>}
		>
			{error && (
				<FleetNotice tone="danger" role="alert">
					The licence text could not be loaded. Reload the page and try again.
				</FleetNotice>
			)}
			{!text && !error && (
				<div className="flex justify-center py-8">
					<RefreshCw
						className="h-6 w-6 animate-spin text-primary-600"
						aria-label="Loading"
					/>
				</div>
			)}
			{text && (
				<pre className="whitespace-pre-wrap font-sans text-sm text-secondary-700 [overflow-wrap:anywhere] dark:text-secondary-200">
					{text}
				</pre>
			)}
			{url && (
				<p className="text-sm text-secondary-600 dark:text-secondary-300">
					Also at{" "}
					<a
						href={url}
						target="_blank"
						rel="noopener noreferrer"
						className="font-medium text-primary-600 underline [overflow-wrap:anywhere] dark:text-primary-400"
					>
						{url}
					</a>
				</p>
			)}
		</FleetDialog>
	);
};

export default LicenceTextDialog;
