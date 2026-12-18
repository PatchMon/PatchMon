import { AlertCircle, KeyRound, RefreshCw } from "lucide-react";
import { useEffect, useId, useState } from "react";
import { Link, useLocation } from "react-router-dom";
import AmbientBackground from "../components/glass/AmbientBackground";
import { useTheme } from "../contexts/ThemeContext";
import { oidcAPI } from "../utils/api";
import { isSameOriginPath } from "../utils/portalAssertion";

const COPY = {
	oidc: {
		title: "Connect your SSO",
		expired: "This SSO sign-in has expired. Sign in with SSO again.",
		uses: "already uses",
		confirm: "To connect your SSO sign-in to it, confirm it is yours once with",
		after: "After that, SSO signs you straight in.",
		tooMany:
			"Too many failed attempts. Wait a few minutes, then sign in with SSO again.",
	},
	portal: {
		title: "Connect your client portal",
		expired: "This sign-in has expired. Start again from the sign-in page.",
		uses: "uses",
		confirm:
			"To sign in to it through the client portal, confirm it is yours with",
		after:
			"After that, the client portal signs you straight in while this email address matches your client portal account.",
		tooMany:
			"Too many failed attempts. Wait a few minutes, then start again from the sign-in page.",
	},
};

const errorFor = (err, copy) => {
	const status = err.response?.status;
	if (status === 429) return copy.tooMany;
	return (
		err.response?.data?.error ||
		err.response?.data?.message ||
		"Something went wrong. Try again."
	);
};

const ConnectSso = () => {
	const { isGlass } = useTheme();
	const location = useLocation();
	const passwordId = useId();
	const tokenId = useId();
	const [pending, setPending] = useState(null);
	const [expired, setExpired] = useState(false);
	const [loading, setLoading] = useState(true);
	const [password, setPassword] = useState("");
	const [token, setToken] = useState("");
	const [error, setError] = useState("");
	const [submitting, setSubmitting] = useState(false);

	useEffect(() => {
		let cancelled = false;
		oidcAPI
			.pendingLink()
			.then((res) => {
				if (!cancelled) setPending(res.data);
			})
			.catch(() => {
				if (!cancelled) setExpired(true);
			})
			.finally(() => {
				if (!cancelled) setLoading(false);
			});
		return () => {
			cancelled = true;
		};
	}, []);

	const copy =
		pending?.method === "portal" ||
		(!pending && location.state?.via === "portal")
			? COPY.portal
			: COPY.oidc;

	const handleSubmit = async (e) => {
		e.preventDefault();
		if (submitting) return;
		if (pending?.requiresPassword && !password.trim()) {
			setError("Enter your PatchMon password");
			return;
		}
		if (pending?.requiresTfa && !token.trim()) {
			setError("Enter the code from your authenticator app");
			return;
		}
		setSubmitting(true);
		setError("");
		try {
			const res = await oidcAPI.confirmLink(password, token);
			const redirect = res.data?.redirect;
			window.location.assign(isSameOriginPath(redirect) ? redirect : "/");
		} catch (err) {
			if (err.response?.status === 410) {
				setExpired(true);
			} else {
				setError(errorFor(err, copy));
			}
			setSubmitting(false);
		}
	};

	const proof = pending?.requiresPassword
		? pending?.requiresTfa
			? "its PatchMon password and the code from your authenticator app"
			: "its PatchMon password"
		: "the code from your authenticator app";

	return (
		<div className="min-h-screen relative flex items-center justify-center bg-secondary-900 overflow-hidden py-12 px-4 sm:px-6 lg:px-8">
			{isGlass ? (
				<AmbientBackground />
			) : (
				<div
					aria-hidden="true"
					className="patchmon-mesh-bg absolute inset-0 w-full h-full"
				/>
			)}
			<div
				className={`relative z-10 max-w-md w-full space-y-6 rounded-2xl shadow-2xl p-8 lg:p-10 ${
					isGlass
						? "bg-white/85 dark:bg-secondary-900/65 backdrop-blur-xl backdrop-saturate-150 ring-1 ring-white/50 dark:ring-white/10"
						: "bg-white dark:bg-secondary-900"
				}`}
			>
				<div className="text-center">
					<div className="mx-auto h-12 w-12 flex items-center justify-center rounded-full bg-primary-100 dark:bg-primary-900/40">
						<KeyRound className="h-6 w-6 text-primary-600 dark:text-primary-300" />
					</div>
					<h1 className="mt-4 text-xl sm:text-2xl font-bold text-secondary-900 dark:text-secondary-100">
						{copy.title} <span className="whitespace-nowrap">sign-in</span>
					</h1>
				</div>

				{loading && (
					<div className="page-fallback-delayed flex justify-center py-6">
						<RefreshCw className="h-6 w-6 animate-spin text-secondary-400" />
					</div>
				)}

				{!loading && expired && (
					<div className="space-y-6">
						<p className="text-sm text-secondary-700 dark:text-secondary-200">
							{copy.expired}
						</p>
						<Link to="/login" className="btn-primary w-full min-h-[44px]">
							Back to sign in
						</Link>
					</div>
				)}

				{!loading && !expired && pending && (
					<form className="space-y-5" onSubmit={handleSubmit} noValidate>
						<p className="text-sm text-secondary-700 dark:text-secondary-200">
							The PatchMon account{" "}
							<span className="font-medium [overflow-wrap:anywhere]">
								{pending.username}
							</span>{" "}
							{copy.uses} the email{" "}
							<span className="font-medium [overflow-wrap:anywhere]">
								{pending.email}
							</span>
							. {copy.confirm} {proof}. {copy.after}
						</p>
						<p className="text-xs text-secondary-500 dark:text-secondary-400">
							If this is not your account, do not enter a password someone else
							gave you. Go back and tell your PatchMon administrator.
						</p>

						{pending.requiresPassword && (
							<div>
								<label htmlFor={passwordId} className="label mb-1">
									PatchMon password
								</label>
								<input
									id={passwordId}
									type="password"
									autoComplete="current-password"
									// biome-ignore lint/a11y/noAutofocus: the page exists only to take this field
									autoFocus
									className="input"
									value={password}
									onChange={(e) => setPassword(e.target.value)}
								/>
							</div>
						)}

						{pending.requiresTfa && (
							<div>
								<label htmlFor={tokenId} className="label mb-1">
									Authenticator code
								</label>
								<input
									id={tokenId}
									type="text"
									inputMode="text"
									autoComplete="one-time-code"
									maxLength={6}
									className="input"
									value={token}
									onChange={(e) => setToken(e.target.value)}
								/>
								<p className="mt-1 text-xs text-secondary-500 dark:text-secondary-400">
									Six characters from your authenticator app, or a backup code.
								</p>
							</div>
						)}

						{error && (
							<div
								role="alert"
								className="flex gap-2 bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-3"
							>
								<AlertCircle className="h-5 w-5 flex-shrink-0 text-danger-600 dark:text-danger-400" />
								<p className="text-sm text-danger-700 dark:text-danger-300">
									{error}
								</p>
							</div>
						)}

						<button
							type="submit"
							disabled={submitting}
							className="btn-primary w-full min-h-[44px] gap-2 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{submitting && <RefreshCw className="h-4 w-4 animate-spin" />}
							{submitting ? "Connecting..." : "Connect and sign in"}
						</button>
						<div className="text-center">
							<Link
								to="/login"
								className="inline-flex items-center min-h-[44px] text-sm text-primary-600 hover:text-primary-700 dark:text-primary-400"
							>
								Cancel and go back to sign in
							</Link>
						</div>
					</form>
				)}
			</div>
		</div>
	);
};

export default ConnectSso;
