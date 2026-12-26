import { useMutation } from "@tanstack/react-query";
import { Download, RefreshCw } from "lucide-react";
import { useToast } from "../../../contexts/ToastContext";
import { saveBlobResponse } from "../../../utils/saveBlob";
import { fleetAPI } from "./fleetApi";
import { clientErrorText } from "./fleetText";

const FleetCsv = ({ showsBilled }) => {
	const toast = useToast();
	const download = useMutation({
		mutationFn: fleetAPI.csv,
		gcTime: 0,
		onSuccess: (response) => saveBlobResponse(response, "patchmon-fleet.csv"),
		onError: (failure) =>
			toast.error(
				clientErrorText(failure, "Could not make the file. Try again."),
			),
	});
	return (
		<div className="card flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:justify-between sm:p-6">
			<p className="max-w-3xl text-sm text-secondary-600 dark:text-secondary-300">
				Hosts count for 30 days after they last reported, also when they were
				deleted. For a server with several clients the file shows that server's
				own numbers.
				{showsBilled && " The number we bill is at the top of this page."}
			</p>
			<button
				type="button"
				onClick={() => download.mutate()}
				disabled={download.isPending}
				aria-busy={download.isPending || undefined}
				className="btn-outline min-h-[44px] flex-shrink-0 justify-center gap-2 disabled:cursor-not-allowed disabled:opacity-50 md:min-h-0"
			>
				{download.isPending ? (
					<RefreshCw className="h-4 w-4 animate-spin" aria-hidden="true" />
				) : (
					<Download className="h-4 w-4" aria-hidden="true" />
				)}
				Download CSV
			</button>
		</div>
	);
};

export default FleetCsv;
