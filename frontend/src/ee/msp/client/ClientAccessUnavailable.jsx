import { Ban, LogOut } from "lucide-react";
import { useState } from "react";
import { useAuth } from "../../../contexts/AuthContext";

const ClientAccessUnavailable = ({ onSignedOut }) => {
	const { logout } = useAuth();
	const [leaving, setLeaving] = useState(false);

	const signOut = async () => {
		setLeaving(true);
		await logout();
		onSignedOut();
	};

	return (
		<main className="flex min-h-screen items-center justify-center bg-secondary-50 p-4 dark:bg-secondary-900">
			<div
				role="alert"
				className="card w-full max-w-md p-6 text-center sm:p-10"
			>
				<Ban
					className="mx-auto mb-4 h-12 w-12 text-secondary-400"
					aria-hidden="true"
				/>
				<h1 className="mb-2 text-lg font-medium text-secondary-900 dark:text-white">
					Access is currently unavailable
				</h1>
				<p className="mb-6 text-secondary-600 dark:text-secondary-300">
					You cannot use this account right now. Please contact your provider.
				</p>
				<button
					type="button"
					onClick={signOut}
					disabled={leaving}
					className="btn-primary mx-auto flex min-h-[44px] items-center gap-2 disabled:opacity-50"
				>
					<LogOut className="h-4 w-4" aria-hidden="true" />
					Sign out
				</button>
			</div>
		</main>
	);
};

export default ClientAccessUnavailable;
