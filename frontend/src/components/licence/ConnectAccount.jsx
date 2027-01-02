import { RefreshCw } from "lucide-react";
import { useAccountConnect } from "../../hooks/useAccountConnect";
import { useLeaveUnsent } from "../../hooks/useLeaveUnsent";
import { BILLING_PATH } from "../../utils/accountLink";
import AccountLinkError from "./AccountLinkError";

const ConnectAccount = ({
	returnPath = BILLING_PATH,
	purpose = "this page can show your plan, payment method and invoices",
	text,
	label = "Connect",
}) => {
	const connect = useAccountConnect(returnPath);
	const mayLeave = useLeaveUnsent();
	return (
		<>
			<p className="text-sm text-secondary-700 dark:text-secondary-200">
				{text ??
					`Connect takes you to the PatchMon portal to sign in, then brings you back so ${purpose}.`}
			</p>
			{connect.error && (
				<AccountLinkError error={connect.error} returnPath={returnPath} />
			)}
			<button
				type="button"
				onClick={async () => {
					if (await mayLeave()) connect.mutate();
				}}
				disabled={connect.isPending}
				className="btn-outline min-h-[44px] w-fit inline-flex items-center gap-2"
			>
				{connect.isPending && (
					<RefreshCw className="h-4 w-4 animate-spin" aria-hidden="true" />
				)}
				{label}
			</button>
		</>
	);
};

export default ConnectAccount;
