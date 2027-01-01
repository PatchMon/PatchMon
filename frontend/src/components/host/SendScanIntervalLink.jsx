import { useSendScanInterval } from "../../hooks/useSendScanInterval";

const SendScanIntervalLink = ({ hostId, otherChanges }) => {
	const send = useSendScanInterval(hostId);
	return (
		<>
			<button
				type="button"
				onClick={() => send.mutate()}
				disabled={send.isPending}
				className="ml-2 inline-flex items-center min-h-[44px] md:min-h-0 text-xs underline text-primary-600 hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300 disabled:opacity-50 disabled:cursor-not-allowed"
			>
				{send.isPending ? "Sending" : "Send again"}
			</button>
			<span className="block text-xs text-secondary-600 dark:text-secondary-300">
				After sending, the next scan comes one interval later.
				{otherChanges && " Sending also applies this host's pending changes."}
			</span>
		</>
	);
};

export default SendScanIntervalLink;
