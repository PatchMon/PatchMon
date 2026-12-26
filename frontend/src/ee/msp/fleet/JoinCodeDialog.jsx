import { Check, Copy, KeyRound } from "lucide-react";
import { useState } from "react";
import { useConfirm } from "../../../contexts/ConfirmContext";
import { useToast } from "../../../contexts/ToastContext";
import { formatDate } from "../../../utils/api";
import { copyText } from "../../../utils/clipboard";
import FleetDialog, { SubmitButton } from "./FleetDialog";
import FleetNotice from "./FleetNotice";

const JoinCodeDialog = ({ issued, onClose }) => {
	const confirm = useConfirm();
	const toast = useToast();
	const [copied, setCopied] = useState(false);
	const { client, code, expires_at: expiresAt } = issued;

	const copy = async () => {
		if (await copyText(code)) setCopied(true);
		else toast.error("Could not copy the code. Select it and copy it by hand.");
	};

	const close = async () => {
		const done =
			copied ||
			(await confirm({
				title: "Close without copying the code?",
				subtitle: null,
				message:
					"The code cannot be shown again. You can make a new one from the list.",
				confirmLabel: "Close",
				cancelLabel: "Go back",
			}));
		if (done) onClose();
	};

	return (
		<FleetDialog
			title={`Join code for ${client.name}`}
			icon={KeyRound}
			onClose={close}
			onSubmit={close}
			footer={<SubmitButton>Done</SubmitButton>}
		>
			<FleetNotice>Copy the code now. It cannot be shown again.</FleetNotice>
			<div className="flex flex-col gap-2">
				<code
					data-testid="join-code"
					onCopy={() => setCopied(true)}
					className="block select-all rounded-md border border-secondary-200 bg-secondary-50 p-3 font-mono text-sm text-secondary-900 [overflow-wrap:anywhere] dark:border-secondary-600 dark:bg-secondary-900 dark:text-white"
				>
					{code}
				</code>
				<button
					type="button"
					onClick={copy}
					className="btn-outline min-h-[44px] gap-2 self-start md:min-h-0"
				>
					{copied ? (
						<Check className="h-4 w-4 text-success-600" />
					) : (
						<Copy className="h-4 w-4" />
					)}
					<span aria-live="polite">{copied ? "Copied" : "Copy code"}</span>
				</button>
			</div>
			<p className="text-sm text-secondary-700 dark:text-secondary-200">
				The client pastes it on their Licence page, under Join a fleet. For a
				new server it can go into{" "}
				<code className="font-mono">PATCHMON_FLEET_JOIN</code> instead.
			</p>
			<p className="text-sm text-secondary-600 dark:text-secondary-300">
				It works once, until {formatDate(expiresAt)}.{" "}
				{client.code?.confirms_itself
					? "The server that uses it is confirmed at once."
					: "You confirm the server that uses it."}
				{client.provide_licence && " It then gets a licence from you."}
			</p>
		</FleetDialog>
	);
};

export default JoinCodeDialog;
