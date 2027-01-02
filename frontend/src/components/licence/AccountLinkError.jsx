import { AlertCircle } from "lucide-react";
import {
	accountLinkErrorText,
	BILLING_PATH,
	primaryHostURL,
} from "../../utils/accountLink";

const AccountLinkError = ({ error, returnPath = BILLING_PATH }) => {
	const address = primaryHostURL(error);
	return (
		<div
			role="alert"
			className="flex gap-2 bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-3"
		>
			<AlertCircle
				className="h-5 w-5 flex-shrink-0 text-danger-600 dark:text-danger-400"
				aria-hidden="true"
			/>
			<div className="min-w-0 text-sm text-danger-700 dark:text-danger-300">
				<p>{accountLinkErrorText(error)}</p>
				{address && (
					<a
						href={`${address}${returnPath}`}
						className="inline-flex min-h-[44px] items-center break-all font-medium underline"
					>
						{address}
					</a>
				)}
			</div>
		</div>
	);
};

export default AccountLinkError;
