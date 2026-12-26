import { useHasClients } from "./useClientDirectory";

const TEXT =
	"New accounts have no access until you assign them to a client or make them staff.";

export const NewAccountsNote = () =>
	useHasClients() ? (
		<span className="mt-1 block font-medium text-warning-700 dark:text-warning-300">
			{TEXT}
		</span>
	) : null;

export const NewSsoAccountsNote = () =>
	useHasClients() ? (
		<div className="mt-4 rounded-md border border-warning-200 bg-warning-50 p-3 dark:border-warning-800 dark:bg-warning-900/20">
			<p className="text-sm font-medium text-warning-800 dark:text-warning-200">
				{TEXT} An account that gets its role from an SSO group is staff.
			</p>
		</div>
	) : null;
