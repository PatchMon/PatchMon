import { ArrowUpRight, Lock, Mail } from "lucide-react";
import { Link } from "react-router-dom";
import { useAuth } from "../contexts/AuthContext";
import { managedText } from "../ee/msp/fleet/providedText";
import { useInWorkspace } from "../ee/msp/workspaces/useInWorkspace";
import { managerName } from "../utils/edition";

const UpgradeRequiredContent = ({ module: moduleKey, variant = "page" }) => {
	const { canManageLicense, entitlements } = useAuth();

	const label =
		entitlements?.catalogue?.find((entry) => entry.key === moduleKey)?.label ??
		moduleKey;
	const inWorkspace = useInWorkspace();
	const manager = managerName(entitlements);
	const link =
		!manager && !inWorkspace && canManageLicense()
			? { to: "/settings/licence", text: "Open Licence settings" }
			: null;

	const containerCls =
		variant === "inline"
			? "py-8 px-4"
			: variant === "modal"
				? ""
				: "max-w-3xl mx-auto py-12 px-4";

	return (
		<div className={containerCls}>
			<div className="card p-6 sm:p-10 text-center">
				<div className="flex items-center justify-center mb-6">
					<div className="rounded-full p-4 bg-secondary-100 dark:bg-secondary-700 text-secondary-600 dark:text-secondary-300">
						<Lock className="h-8 w-8" />
					</div>
				</div>
				<h2 className="text-2xl font-bold text-secondary-900 dark:text-white mb-3">
					{label}
				</h2>
				<p className="text-secondary-600 dark:text-secondary-300 mb-6">
					This needs a licence that includes {label}.
				</p>
				{link ? (
					<Link
						to={link.to}
						className="btn-primary inline-flex items-center gap-2 min-h-[44px]"
					>
						{link.text}
						<ArrowUpRight className="h-4 w-4" />
					</Link>
				) : (
					<div className="inline-flex items-start gap-3 px-4 py-3 rounded-md bg-primary-50 dark:bg-primary-900/20 border border-primary-200 dark:border-primary-800 text-sm text-primary-800 dark:text-primary-200 max-w-md text-left">
						<Mail className="h-4 w-4 mt-0.5 flex-shrink-0" />
						<span className="min-w-0 [overflow-wrap:anywhere]">
							{inWorkspace
								? "Ask your provider."
								: manager
									? managedText(manager)
									: "Ask an administrator."}
						</span>
					</div>
				)}
			</div>
		</div>
	);
};

export default UpgradeRequiredContent;
