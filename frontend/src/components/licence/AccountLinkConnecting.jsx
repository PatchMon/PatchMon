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

const NOT_CONFIRMED = "Your PatchMon account could not be confirmed";

const STOPPED = {
	signed_out: {
		title: "Sign in to PatchMon first",
		text: "You are not signed in to PatchMon in this browser any more, so your account was not connected. Sign in, then press Connect again on the",
		to: "/login",
		label: "Sign in",
	},
	other_user: {
		title: "Your PatchMon account was not connected",
		text: "Somebody else is signed in to PatchMon in this browser now. Sign in as yourself, then press Connect again on the",
		to: "/",
		label: "Open PatchMon",
	},
	expired: {
		title: NOT_CONFIRMED,
		text: "This attempt has expired. Press Connect again on the",
	},
};

const Stopped = ({ why, returnPath, Shell }) => {
	const page = returnPathLabel(returnPath);
	const {
		title,
		text,
		to = returnPath,
		label = `Back to ${page}`,
	} = STOPPED[why];
	return (
		<Shell title={title}>
			<div className="space-y-6">
				<p
					role="alert"
					className="text-sm text-secondary-700 dark:text-secondary-200"
				>
					{text} {page} page.
				</p>
				<Link to={to} replace className="btn-primary w-full min-h-[44px]">
					{label}
				</Link>
			</div>
		</Shell>
	);
};

const Connecting = ({ request, returnPath, Shell }) => {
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
		<Shell title={NOT_CONFIRMED}>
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

const AccountLinkConnecting = ({ stopped, ...link }) =>
	stopped ? <Stopped why={stopped} {...link} /> : <Connecting {...link} />;

export default AccountLinkConnecting;
