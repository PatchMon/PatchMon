import { useClientsAccess } from "../useClientsAccess";
import { useNewAccountsWait } from "./useClientDirectory";

const useNote = () => {
	const { licensed } = useClientsAccess();
	const wait = useNewAccountsWait();
	if (!wait) return null;
	return licensed
		? "New accounts have no access until you assign them to a client or make them internal."
		: "New accounts have no access until you make them internal.";
};

export const NewAccountsNote = () => {
	const note = useNote();
	return note ? (
		<span className="mt-1 block font-medium text-warning-700 dark:text-warning-300">
			{note}
		</span>
	) : null;
};

export const NewSsoAccountsNote = () => {
	const note = useNote();
	return note ? (
		<div className="mt-4 rounded-md border border-warning-200 bg-warning-50 p-3 dark:border-warning-800 dark:bg-warning-900/20">
			<p className="text-sm font-medium text-warning-800 dark:text-warning-200">
				{note} An account that gets its role from an SSO group is internal.
			</p>
		</div>
	) : null;
};
