import { AlertTriangle, Check, Copy, Info, RefreshCw } from "lucide-react";
import { useState } from "react";
import { useToast } from "../../../contexts/ToastContext";
import { copyText } from "../../../utils/clipboard";

const FALLBACK = {
	not_set_up:
		"Client logins are set up when the first client user is added, or when the first scheduled report for a client runs.",
	needs_admin:
		"PatchMon's database user may not create the role that client logins need. Ask a database administrator to run this once, then check again.",
};
const UNAVAILABLE = "Client logins are not available on this server.";

const SetupSql = ({ sql, children }) => {
	const toast = useToast();
	const [copied, setCopied] = useState(false);
	const copy = async () => {
		if (await copyText(sql)) setCopied(true);
		else toast.error("Could not copy. Select the text and copy it yourself.");
	};
	return (
		<div className="mt-3">
			<pre className="max-h-60 overflow-auto rounded-md bg-secondary-900 p-3 font-mono text-xs text-white">
				{sql}
			</pre>
			<div className="mt-2 flex flex-wrap gap-2">
				<button
					type="button"
					onClick={copy}
					className="btn-outline min-h-[44px] gap-2 md:min-h-0"
				>
					{copied ? (
						<Check className="h-4 w-4" />
					) : (
						<Copy className="h-4 w-4" />
					)}
					{copied ? "Copied" : "Copy SQL"}
				</button>
				{children}
			</div>
		</div>
	);
};

const LoginsState = ({ logins, onCheck, checking = false }) => {
	const state = logins?.state;
	if (!state || state === "ready") return null;
	const info = state === "not_set_up";
	const Icon = info ? Info : AlertTriangle;
	return (
		<section
			aria-label="Client logins"
			className={`rounded-md border p-4 text-sm ${
				info
					? "border-primary-200 bg-primary-50 text-primary-800 dark:border-primary-700 dark:bg-primary-900/30 dark:text-primary-100"
					: "border-warning-200 bg-warning-50 text-warning-800 dark:border-warning-700 dark:bg-warning-900/30 dark:text-warning-200"
			}`}
		>
			<div className="flex items-start gap-3">
				<Icon className="h-5 w-5 flex-shrink-0" aria-hidden="true" />
				<div className="min-w-0 flex-1">
					<p>{logins.message || FALLBACK[state] || UNAVAILABLE}</p>
					{state === "needs_admin" && logins.sql && (
						<SetupSql key={logins.sql} sql={logins.sql}>
							{onCheck && (
								<button
									type="button"
									onClick={() => onCheck()}
									disabled={checking}
									className="btn-outline min-h-[44px] gap-2 disabled:opacity-50 md:min-h-0"
								>
									<RefreshCw
										className={`h-4 w-4 ${checking ? "animate-spin" : ""}`}
									/>
									Check again
								</button>
							)}
						</SetupSql>
					)}
				</div>
			</div>
		</section>
	);
};

export default LoginsState;
