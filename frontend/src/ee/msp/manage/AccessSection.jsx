import { EXTERNAL, INTERNAL } from "./userAccess";

const AccessSection = ({ access, onMakeExternal, onMakeInternal }) => (
	<div className="border-t border-secondary-200 pt-4 dark:border-secondary-600">
		<p className="text-sm font-medium text-secondary-700 dark:text-secondary-200">
			Access
		</p>
		<p className="mt-1 text-sm text-secondary-500 dark:text-secondary-400">
			{access.kind === INTERNAL
				? "Internal: the role decides what this user sees and does on every host."
				: access.kind === EXTERNAL
					? `External: sees only the hosts of ${access.clientName ?? "one client"}.`
					: "Waiting for access: sees nothing yet."}
		</p>
		<button
			type="button"
			onClick={onMakeExternal ?? onMakeInternal}
			className="btn-outline mt-3 min-h-[44px] md:min-h-0"
		>
			{onMakeExternal ? "Make external" : "Make internal"}
		</button>
	</div>
);

export default AccessSection;
