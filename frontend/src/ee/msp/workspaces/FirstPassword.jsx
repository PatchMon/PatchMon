import { Check, Copy } from "lucide-react";
import { useEffect, useState } from "react";
import { useToast } from "../../../contexts/ToastContext";
import { copyText } from "../../../utils/clipboard";
import FleetNotice from "../fleet/FleetNotice";

const FirstPassword = ({ workspace, password }) => {
	const toast = useToast();
	const [copied, setCopied] = useState(false);

	useEffect(() => {
		if (copied) return undefined;
		const ask = (event) => event.preventDefault();
		window.addEventListener("beforeunload", ask);
		return () => window.removeEventListener("beforeunload", ask);
	}, [copied]);

	const copy = async () => {
		if (await copyText(password)) setCopied(true);
		else {
			toast.error(
				"Could not copy the password. Select it and copy it by hand.",
			);
		}
	};

	return (
		<section
			aria-labelledby="first-password"
			className="card flex flex-col gap-4 p-4 sm:p-6"
		>
			<h2
				id="first-password"
				className="text-lg font-medium text-secondary-900 dark:text-white"
			>
				First sign-in for {workspace.administrator.username}
			</h2>
			<FleetNotice role="alert">
				Copy the password now. It is shown only this once: when you leave or
				reload this page, it is gone. PatchMon does not keep it.
			</FleetNotice>
			<dl className="grid grid-cols-1 gap-4 text-sm sm:grid-cols-2">
				<div className="min-w-0">
					<dt className="text-secondary-500 dark:text-secondary-400">
						Address
					</dt>
					<dd className="font-medium text-secondary-900 [overflow-wrap:anywhere] dark:text-white">
						https://{workspace.address}
					</dd>
				</div>
				<div className="min-w-0">
					<dt className="text-secondary-500 dark:text-secondary-400">
						Username
					</dt>
					<dd className="font-medium text-secondary-900 [overflow-wrap:anywhere] dark:text-white">
						{workspace.administrator.username}
					</dd>
				</div>
			</dl>
			<div className="flex flex-col gap-2">
				<p className="text-sm text-secondary-500 dark:text-secondary-400">
					Password
				</p>
				<code
					data-testid="first-password"
					onCopy={() => setCopied(true)}
					className="block select-all rounded-md border border-secondary-200 bg-secondary-50 p-3 font-mono text-sm text-secondary-900 [overflow-wrap:anywhere] dark:border-secondary-600 dark:bg-secondary-900 dark:text-white"
				>
					{password}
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
					<span aria-live="polite">{copied ? "Copied" : "Copy password"}</span>
				</button>
			</div>
			<p className="text-sm text-secondary-600 dark:text-secondary-300">
				Send it to them separately from the address. At the first sign-in they
				choose their own password and set up two-factor authentication.
			</p>
		</section>
	);
};

export default FirstPassword;
