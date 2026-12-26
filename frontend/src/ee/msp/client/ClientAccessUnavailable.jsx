import { Ban, Hourglass, LogOut, RefreshCw } from "lucide-react";
import { useState } from "react";
import { useAuth } from "../../../contexts/AuthContext";

const TEXT = {
	refused: {
		icon: Ban,
		title: "Access is currently unavailable",
		text: "You cannot use this account right now. Please contact your provider.",
	},
	waiting: {
		icon: Hourglass,
		title: "Your account is waiting for access",
		text: "Your provider has to give this account access first. Ask them, then sign in again.",
	},
};

const ClientAccessUnavailable = ({ waiting = false, onSignedOut }) => {
	const { logout } = useAuth();
	const [leaving, setLeaving] = useState(false);
	const { icon: Icon, title, text } = waiting ? TEXT.waiting : TEXT.refused;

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
				<Icon
					className="mx-auto mb-4 h-12 w-12 text-secondary-400"
					aria-hidden="true"
				/>
				<h1 className="mb-2 text-lg font-medium text-secondary-900 dark:text-white">
					{title}
				</h1>
				<p className="mb-6 text-secondary-600 dark:text-secondary-300">
					{text}
				</p>
				<div className="flex flex-wrap justify-center gap-3">
					{waiting && (
						<button
							type="button"
							onClick={() => window.location.reload()}
							className="btn-primary flex min-h-[44px] items-center gap-2"
						>
							<RefreshCw className="h-4 w-4" aria-hidden="true" />
							Check again
						</button>
					)}
					<button
						type="button"
						onClick={signOut}
						disabled={leaving}
						className={`${waiting ? "btn-outline" : "btn-primary"} flex min-h-[44px] items-center gap-2 disabled:opacity-50`}
					>
						<LogOut className="h-4 w-4" aria-hidden="true" />
						Sign out
					</button>
				</div>
			</div>
		</main>
	);
};

export default ClientAccessUnavailable;
