import { useHasClients } from "./useClientDirectory";

const NewAccountsNote = ({ sso = false }) =>
	useHasClients() ? (
		<span className="mt-1 block font-medium text-warning-700 dark:text-warning-300">
			New accounts have no access until you assign them to a client or make them
			staff.
			{sso && " An account that gets its role from an SSO group is staff."}
		</span>
	) : null;

export default NewAccountsNote;
