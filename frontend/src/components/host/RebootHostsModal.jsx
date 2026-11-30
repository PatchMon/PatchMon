import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Power, X } from "lucide-react";
import { useState } from "react";
import { adminHostsAPI } from "../../utils/api";
import ModalPortal from "../ui/ModalPortal";

const nameOf = (h) => h.friendly_name || h.hostname || h.id;
const plural = (n) => `${n} host${n !== 1 ? "s" : ""}`;

// hosts: hosts known to need a restart. otherIds: selected hosts whose state is
// not loaded here; the server restarts those only if they need it.
const RebootHostsModal = ({ hosts, otherIds = [], skipped = 0, onClose }) => {
	const queryClient = useQueryClient();
	const [delay, setDelay] = useState("1");
	const [reason, setReason] = useState("");
	// Frozen at open: a background refetch must not change what is being confirmed.
	const [targets] = useState({ hosts, otherIds, skipped });
	const ids = [...targets.hosts.map((h) => h.id), ...targets.otherIds];
	const minutes = Number(delay);
	const delayValid =
		delay.trim() !== "" &&
		Number.isInteger(minutes) &&
		minutes >= 1 &&
		minutes <= 60;

	const mutation = useMutation({
		mutationFn: () =>
			adminHostsAPI
				.bulkRebootHosts(ids, { delayMinutes: minutes, reason: reason.trim() })
				.then((res) => res.data),
		onSettled: () => {
			queryClient.invalidateQueries({ queryKey: ["hosts"] });
			for (const id of ids) {
				queryClient.invalidateQueries({ queryKey: ["host", id] });
			}
		},
	});
	const results = mutation.data?.results;

	return (
		<ModalPortal>
			<div className="fixed inset-0 bg-black bg-opacity-50 flex items-center justify-center z-[120]">
				<div
					role="dialog"
					aria-modal="true"
					aria-labelledby="reboot-hosts-title"
					className="bg-white dark:bg-secondary-800 rounded-lg shadow-xl max-w-md w-full mx-4 max-h-[90vh] overflow-y-auto"
				>
					<div className="px-6 py-4 border-b border-secondary-200 dark:border-secondary-600 flex items-center justify-between">
						<h3
							id="reboot-hosts-title"
							className="text-lg font-medium text-secondary-900 dark:text-white flex items-center gap-2"
						>
							<Power className="h-5 w-5 text-warning-600" />
							Reboot {plural(ids.length)}
						</h3>
						<button
							type="button"
							onClick={onClose}
							disabled={mutation.isPending}
							aria-label="Close"
							className="text-secondary-400 hover:text-secondary-600 dark:text-white"
						>
							<X className="h-5 w-5" />
						</button>
					</div>

					{results ? (
						<div className="px-6 py-4 space-y-4">
							<p className="text-sm text-secondary-900 dark:text-white">
								{mutation.data.message}
							</p>
							<ul className="max-h-64 overflow-y-auto text-sm space-y-2">
								{results.map((r) => (
									<li key={r.host_id}>
										<span className="font-medium text-secondary-900 dark:text-white">
											{r.name || r.host_id}
										</span>
										<span
											className={`block ${
												r.code === "scheduled"
													? "text-success-600 dark:text-success-400"
													: "text-danger-600 dark:text-danger-400"
											}`}
										>
											{r.message}
										</span>
									</li>
								))}
							</ul>
							<div className="flex justify-end">
								<button type="button" onClick={onClose} className="btn-primary">
									Done
								</button>
							</div>
						</div>
					) : (
						<form
							className="px-6 py-4 space-y-4"
							onSubmit={(e) => {
								e.preventDefault();
								if (delayValid && !mutation.isPending) mutation.mutate();
							}}
						>
							<p className="text-sm text-secondary-600 dark:text-white">
								Hosts restart after the delay below and are unreachable until
								they are back. Hosts being patched, or that do not report
								needing a restart, are left alone.
							</p>
							{targets.hosts.length > 0 && (
								<ul className="max-h-32 overflow-y-auto bg-secondary-50 dark:bg-secondary-700 rounded-md p-3 text-sm text-secondary-700 dark:text-white">
									{targets.hosts.map((h) => (
										<li key={h.id}>{nameOf(h)}</li>
									))}
								</ul>
							)}
							{targets.otherIds.length > 0 && (
								<p className="text-sm text-warning-700 dark:text-warning-300">
									{plural(targets.otherIds.length)} not on this page will also
									be rebooted if needed.
								</p>
							)}
							{targets.skipped > 0 && (
								<p className="text-sm text-secondary-500 dark:text-secondary-300">
									{plural(targets.skipped)} skipped: no restart needed.
								</p>
							)}
							<label className="block text-sm text-secondary-700 dark:text-white">
								Delay in minutes (1 to 60)
								<input
									type="number"
									min="1"
									max="60"
									step="1"
									value={delay}
									onChange={(e) => setDelay(e.target.value)}
									className="input mt-1 w-full"
								/>
							</label>
							<label className="block text-sm text-secondary-700 dark:text-white">
								Reason (optional, shown to logged-in users)
								<input
									type="text"
									maxLength={200}
									value={reason}
									onChange={(e) => setReason(e.target.value)}
									className="input mt-1 w-full"
								/>
							</label>
							{mutation.isError && (
								<p role="alert" className="text-sm text-danger-600">
									{mutation.error.response?.data?.error ||
										"No answer from the server. Some hosts may still reboot; check them before trying again."}
								</p>
							)}
							<div className="flex justify-end gap-3">
								<button
									type="button"
									onClick={onClose}
									disabled={mutation.isPending}
									className="btn-outline"
								>
									Cancel
								</button>
								<button
									type="submit"
									disabled={!delayValid || mutation.isPending}
									className="btn-danger"
								>
									{mutation.isPending
										? "Waiting for agents..."
										: `Reboot ${plural(ids.length)}`}
								</button>
							</div>
						</form>
					)}
				</div>
			</div>
		</ModalPortal>
	);
};

export default RebootHostsModal;
