import { AlertCircle, RefreshCw } from "lucide-react";
import { useLayoutEffect, useRef, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import AmbientBackground from "../components/glass/AmbientBackground";
import AccountLinkConnecting from "../components/licence/AccountLinkConnecting";
import { useAuth } from "../contexts/AuthContext";
import { useForcedDark, useTheme } from "../contexts/ThemeContext";
import { takeAccountLinkMarker } from "../utils/accountLink";
import { accountLinkAPI, portalAPI } from "../utils/api";
import {
	isSameOriginPath,
	PORTAL_REAUTH_RETURN,
	takePortalAssertion,
	takePortalReauth,
} from "../utils/portalAssertion";

const MISSING = Symbol("missing assertion");
const MISSING_MESSAGE =
	"This sign-in link is incomplete or has already been used. Start again from the sign-in page.";

const messageFor = (err) => {
	const status = err?.response?.status;
	if (!err?.response) {
		return "PatchMon could not be reached. Check your connection, then start again from the sign-in page.";
	}
	if (status === 429) {
		return "Too many sign-in attempts. Wait a few minutes, then start again from the sign-in page.";
	}
	if (status === 404) {
		return "Sign-in with your PatchMon account is not available here.";
	}
	return (
		err.response.data?.error ||
		"Sign-in with your PatchMon account failed. Start again from the sign-in page."
	);
};

const Shell = ({ title, children }) => {
	const { isGlass } = useTheme();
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
					<img
						src="/assets/logo_square_default.svg"
						alt=""
						className="mx-auto h-12 w-12"
					/>
					<h1 className="mt-4 break-words text-xl sm:text-2xl font-bold text-secondary-900 dark:text-secondary-100">
						{title}
					</h1>
				</div>
				{children}
			</div>
		</div>
	);
};

const answer = (res) => res.data ?? {};

const begin = (userId) => {
	const assertion = takePortalAssertion();
	if (!assertion) return { request: Promise.reject(MISSING) };
	const marker = takeAccountLinkMarker(assertion);
	if (!marker) return { request: portalAPI.callback(assertion).then(answer) };
	const { returnPath } = marker;
	const stopped =
		(!userId && "signed_out") ||
		(userId !== marker.userId && "other_user") ||
		(marker.expired && "expired");
	return {
		link: stopped
			? { returnPath, stopped }
			: {
					returnPath,
					request: accountLinkAPI.cloudComplete(assertion).then(answer),
				},
	};
};

const PortalSignIn = () => {
	useForcedDark();
	const navigate = useNavigate();
	const { user } = useAuth();
	const userId = user?.id;
	const started = useRef(null);
	const [link, setLink] = useState(null);
	const [error, setError] = useState("");

	useLayoutEffect(() => {
		if (!started.current) started.current = begin(userId);
		const { request, link: connecting } = started.current;
		let cancelled = false;
		if (connecting) {
			connecting.request?.catch(() => {});
			setLink(connecting);
			return undefined;
		}
		request.then(
			(data) => {
				if (cancelled) return;
				if (data.requiresTfa && data.tfaTicket) {
					navigate("/login", {
						replace: true,
						state: {
							portalTfa: { username: data.username, tfaTicket: data.tfaTicket },
						},
					});
					return;
				}
				const target = isSameOriginPath(data.redirect) ? data.redirect : "/";
				if (data.confirmLink) {
					navigate(target, { replace: true, state: { via: "portal" } });
					return;
				}
				sessionStorage.removeItem("explicit_logout");
				window.location.replace(
					takePortalReauth() ? PORTAL_REAUTH_RETURN : target,
				);
			},
			(err) => {
				if (cancelled) return;
				setError(err === MISSING ? MISSING_MESSAGE : messageFor(err));
			},
		);
		return () => {
			cancelled = true;
		};
	}, [navigate, userId]);

	if (link) return <AccountLinkConnecting {...link} Shell={Shell} />;

	return (
		<Shell title={error ? "Sign-in did not complete" : "Signing you in"}>
			{!error && (
				<div
					role="status"
					className="page-fallback-delayed flex flex-col items-center gap-3 py-4"
				>
					<RefreshCw className="h-6 w-6 animate-spin text-secondary-400" />
					<p className="text-sm text-secondary-600 dark:text-secondary-300">
						Checking your PatchMon account
					</p>
				</div>
			)}

			{error && (
				<div className="space-y-6">
					<div
						role="alert"
						className="flex gap-2 bg-danger-50 dark:bg-danger-900/30 border border-danger-200 dark:border-danger-700 rounded-md p-3"
					>
						<AlertCircle className="h-5 w-5 flex-shrink-0 text-danger-600 dark:text-danger-400" />
						<p className="text-sm text-danger-700 dark:text-danger-300">
							{error}
						</p>
					</div>
					<Link to="/login" replace className="btn-primary w-full min-h-[44px]">
						Back to sign in
					</Link>
				</div>
			)}
		</Shell>
	);
};

export default PortalSignIn;
