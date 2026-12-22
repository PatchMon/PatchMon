import { RefreshCw } from "lucide-react";
import { useEffect, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { useAuth } from "../../contexts/AuthContext";
import { useSettings } from "../../contexts/SettingsContext";
import { useAccountConnect } from "../../hooks/useAccountConnect";
import {
	emailToConfirm,
	returnPathLabel,
	safeReturnPath,
} from "../../utils/accountLink";
import AccountLinkError from "./AccountLinkError";

const AccountLinkConnecting = ({ request, returnPath, Shell }) => {
	const navigate = useNavigate();
	const { user } = useAuth();
	const { isLoading: settingsLoading } = useSettings();
	const connect = useAccountConnect(returnPath);
	const [failure, setFailure] = useState(null);

	useEffect(() => {
		let cancelled = false;
		request.then(
			(data) => {
				if (cancelled) return;
				navigate(safeReturnPath(data.return_path), { replace: true });
			},
			(err) => {
				if (!cancelled) setFailure(err);
			},
		);
		return () => {
			cancelled = true;
		};
	}, [request, navigate]);

	const error = connect.error ?? failure;
	const email = connect.error ? null : emailToConfirm(failure);
	const signedOut = error?.response?.status === 401;
	const back = (
		<Link to={returnPath} replace className="btn-outline w-full min-h-[44px]">
			{email ? "Cancel" : `Back to ${returnPathLabel(returnPath)}`}
		</Link>
	);

	if (!error) {
		return (
			<Shell title="Checking your PatchMon account">
				<div
					role="status"
					className="page-fallback-delayed flex flex-col items-center gap-3 py-4"
				>
					<RefreshCw
						className="h-6 w-6 animate-spin text-secondary-400"
						aria-hidden="true"
					/>
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						This can take a few seconds
					</p>
				</div>
			</Shell>
		);
	}

	if (email) {
		return (
			<Shell
				title={
					<>
						Connect as <bdi>{email}</bdi>?
					</>
				}
			>
				<div className="space-y-6">
					<div
						role="alert"
						className="space-y-2 break-words text-sm text-secondary-700 dark:text-secondary-200"
					>
						{user?.email && (
							<p>
								You are signed in to PatchMon as <bdi>{user.email}</bdi>.
							</p>
						)}
						<p>
							The PatchMon portal is signed in with a different email address.
							Connect only if that account is yours.
						</p>
					</div>
					<div className="flex flex-col gap-3">
						<button
							type="button"
							onClick={() => connect.mutate(email)}
							disabled={connect.isPending || settingsLoading === true}
							className="btn-primary w-full min-h-[44px] inline-flex items-center justify-center gap-2"
						>
							{connect.isPending && (
								<RefreshCw
									className="h-4 w-4 animate-spin"
									aria-hidden="true"
								/>
							)}
							Connect
						</button>
						{back}
					</div>
				</div>
			</Shell>
		);
	}

	return (
		<Shell title="Your PatchMon account could not be confirmed">
			<div className="space-y-6">
				<AccountLinkError error={error} returnPath={returnPath} />
				{signedOut ? (
					<Link to="/login" replace className="btn-primary w-full min-h-[44px]">
						Sign in
					</Link>
				) : (
					back
				)}
			</div>
		</Shell>
	);
};

export default AccountLinkConnecting;
