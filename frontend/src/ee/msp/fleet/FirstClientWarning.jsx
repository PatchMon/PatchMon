import { Link } from "react-router-dom";

const CHECK_USERS = "Check your list of users";

const FirstClientWarning = ({ canOpenUsers }) => (
	<p className="rounded-md border border-warning-200 bg-warning-50 p-3 text-sm text-warning-800 dark:border-warning-700 dark:bg-warning-900/30 dark:text-warning-200">
		Everybody who already has an account here is internal and sees the hosts of
		all clients.{" "}
		{canOpenUsers ? (
			<Link to="/settings/users" className="font-medium underline">
				{CHECK_USERS}
			</Link>
		) : (
			CHECK_USERS
		)}{" "}
		first. Once you have a client, a new account has no access until you assign
		it.
	</p>
);

export default FirstClientWarning;
