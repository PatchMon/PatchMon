import {
	AlertCircle,
	ArrowLeft,
	Eye,
	EyeOff,
	Lock,
	Mail,
	User,
} from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";

import { useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { LoginCommunityLinks } from "../components/CommunityLinks";
import DiscordIcon from "../components/DiscordIcon";
import AmbientBackground from "../components/glass/AmbientBackground";
import { useMotionAllowed } from "../components/glass/useMotionAllowed";
import Toggle from "../components/ui/Toggle";
import { useAuth } from "../contexts/AuthContext";
import { useForcedDark, useTheme } from "../contexts/ThemeContext";
import { authAPI, getGlobalTimezone, isCorsError } from "../utils/api";
import {
	clearDiscordLinkStarted,
	DISCORD_NOT_FINISHED_PATH,
	DISCORD_SIGNED_OUT_TEXT,
	discordLinkStarted,
} from "../utils/discordLink";
import { emailError } from "../utils/email";
import { LOGIN_EXIT_MS, markShellEntrance } from "../utils/loginTransition";
import { resolveLogoPath } from "../utils/logoPaths";
import {
	claimPortalAutoStart,
	PORTAL_BUTTON_TEXT,
	PORTAL_CONFIG_URL,
	PORTAL_LOGIN_URL,
	PORTAL_REAUTH_RETURN,
	takePortalReauth,
	wantsPortalAutoStart,
} from "../utils/portalAssertion";
import {
	formatReleaseDate,
	isIsoDate,
	nameRepeatsVersion,
	releaseExcerpt,
} from "../utils/releaseExcerpt";
import { leaveForReturnTo, safeReturnTo } from "../utils/returnTo";
import { prefetchRoute } from "../utils/routePrefetch";
import { usernameAtError } from "../utils/username";
import { compareVersions, isUpdateAvailable } from "../utils/version";

const withVersionPrefix = (version) => `v${String(version).replace(/^v/i, "")}`;

const Login = () => {
	const usernameId = useId();
	const firstNameId = useId();
	const lastNameId = useId();
	const emailId = useId();
	const passwordId = useId();
	const tokenId = useId();
	const rememberMeId = useId();
	const { login, setAuthState, isAuthenticated } = useAuth();
	const signedIn = isAuthenticated?.() === true;
	const { isGlass } = useTheme();
	useForcedDark();
	const motionAllowed = useMotionAllowed();
	const [leaving, setLeaving] = useState(false);
	const exitTimer = useRef(null);

	useEffect(() => () => window.clearTimeout(exitTimer.current), []);
	const location = useLocation();
	const portalTfa = location.state?.portalTfa;
	const [searchParams, setSearchParams] = useSearchParams();
	const discordTfa = searchParams.get("tfa") === "discord";
	const cameFromPortal = useRef(Boolean(portalTfa));
	const [isSignupMode, setIsSignupMode] = useState(false);
	const [formData, setFormData] = useState({
		username: "",
		email: "",
		password: "",
		firstName: "",
		lastName: "",
	});
	const [tfaData, setTfaData] = useState({
		token: "",
		remember_me: false,
	});
	const [showPassword, setShowPassword] = useState(false);
	const [isLoading, setIsLoading] = useState(false);
	const [error, setError] = useState("");
	const [requiresTfa, setRequiresTfa] = useState(
		discordTfa || Boolean(portalTfa?.tfaTicket),
	);
	// Single-use proof that the password step already succeeded. Empty after Discord: the server keeps that one in a cookie.
	const [tfaTicket, setTfaTicket] = useState(portalTfa?.tfaTicket || "");
	const [tfaUsername, setTfaUsername] = useState(portalTfa?.username || "");
	const [signupEnabled, setSignupEnabled] = useState(false);
	// null = not yet loaded; don't fetch GitHub until we know the setting
	const [showGithubVersionOnLogin, setShowGithubVersionOnLogin] =
		useState(null);
	const [latestRelease, setLatestRelease] = useState(null);
	const [currentVersion, setCurrentVersion] = useState(null);
	const [oidcConfig, setOidcConfig] = useState({
		enabled: false,
		buttonText: "Login with SSO",
		disableLocalAuth: false,
		passwordFallback: false,
	});
	const [oidcConfigLoaded, setOidcConfigLoaded] = useState(false);
	const [discordConfig, setDiscordConfig] = useState({
		enabled: false,
		buttonText: "Login with Discord",
	});
	const [portalEnabled, setPortalEnabled] = useState(false);
	const [portalSetupFlag, setPortalSetupFlag] = useState(false);
	const [portalConfigLoaded, setPortalConfigLoaded] = useState(false);
	const [oidcProcessed, setOidcProcessed] = useState(false); // Track if OIDC callback was processed

	const navigate = useNavigate();
	const returnTo = safeReturnTo(searchParams.get("return_to"));

	useEffect(() => {
		if (portalTfa) {
			navigate(`${location.pathname}${location.search}`, {
				replace: true,
				state: null,
			});
		}
	}, [portalTfa, location.pathname, location.search, navigate]);

	const leaveTfa = () => {
		setRequiresTfa(false);
		setTfaTicket("");
		setTfaData({ token: "", remember_me: false });
		if (discordTfa) {
			setSearchParams(
				(params) => {
					params.delete("tfa");
					return params;
				},
				{ replace: true },
			);
		}
	};

	// Logo/favicon settings from login-settings (public, no auth needed)
	const [settings, setSettings] = useState(null);

	// Check login settings (signup enabled and show github version)
	useEffect(() => {
		const checkLoginSettings = async () => {
			try {
				const response = await fetch("/api/v1/settings/login-settings");
				if (response.ok) {
					const data = await response.json();
					setSignupEnabled(data.signup_enabled || false);
					setShowGithubVersionOnLogin(
						data.show_github_version_on_login !== false,
					);
					if (data.current_version) {
						setCurrentVersion(data.current_version);
					}
					if (data.discord) {
						setDiscordConfig(data.discord);
					}
					setSettings(data);
				}
			} catch (error) {
				console.error("Failed to check login settings:", error);
				// Default to disabled on error for security
				setSignupEnabled(false);
				setShowGithubVersionOnLogin(true); // Default to showing on error
			}
		};
		checkLoginSettings();
	}, []);

	// Update browser tab favicon when login-settings loads (before auth, LogoProvider is disabled)
	useEffect(() => {
		if (!settings) return;
		const faviconUrl = resolveLogoPath(settings.favicon, "favicon");
		const encodeLogoPath = (path) => {
			if (!path) return path;
			const parts = path.split("/");
			const filename = parts.pop();
			const directory = parts.join("/");
			return directory
				? `${directory}/${encodeURIComponent(filename)}`
				: encodeURIComponent(filename);
		};
		const encoded = encodeLogoPath(faviconUrl);
		const cacheBuster = settings.updated_at
			? new Date(settings.updated_at).getTime()
			: Date.now();
		const href = `${encoded}?v=${cacheBuster}`;
		const link = document.querySelector('link[rel="icon"]');
		if (link) {
			link.href = href;
		} else {
			const el = document.createElement("link");
			el.rel = "icon";
			el.href = href;
			document.head.appendChild(el);
		}
	}, [settings]);

	// Fetch OIDC configuration
	useEffect(() => {
		const fetchOidcConfig = async () => {
			try {
				const response = await fetch("/api/v1/auth/oidc/config");
				if (!response.ok) {
					throw new Error(`Failed to fetch OIDC config: ${response.status}`);
				}

				const config = await response.json();
				setOidcConfig(config);
			} catch (error) {
				console.error("Failed to fetch OIDC config:", error);
			} finally {
				// Fail open: the server still refuses password login when local auth is disabled.
				setOidcConfigLoaded(true);
			}
		};
		fetchOidcConfig();
	}, []);

	useEffect(() => {
		let cancelled = false;
		fetch(PORTAL_CONFIG_URL)
			.then((response) => (response.ok ? response.json() : null))
			.then((config) => {
				if (cancelled) return;
				setPortalEnabled(config?.enabled === true);
				setPortalSetupFlag(config?.setupViaPortal === true);
			})
			.catch(() => {})
			.finally(() => {
				if (!cancelled) setPortalConfigLoaded(true);
			});
		return () => {
			cancelled = true;
		};
	}, []);

	useEffect(() => {
		if (!portalConfigLoaded) return;
		const params = new URLSearchParams(window.location.search);
		if (!params.has("portal")) return;
		const auto = wantsPortalAutoStart(window.location.search);
		params.delete("portal");
		const rest = params.toString();
		window.history.replaceState(
			window.history.state,
			"",
			`${window.location.pathname}${rest ? `?${rest}` : ""}`,
		);
		if (
			auto &&
			portalEnabled &&
			!params.has("error") &&
			claimPortalAutoStart()
		) {
			sessionStorage.removeItem("explicit_logout");
			window.location.href = PORTAL_LOGIN_URL;
		}
	}, [portalConfigLoaded, portalEnabled]);

	// NOTE: We intentionally do NOT auto-redirect to the IdP when disableLocalAuth
	// is true. Auto-bouncing the user off the login page the moment it mounts is
	// surprising UX: they can't see where they're about to be redirected, error
	// states flash and disappear, and there is no way to cancel. Instead, the
	// password form is hidden (see `!oidcConfig.disableLocalAuth` guards further
	// down the JSX) and the SSO button is the single clear call-to-action. One
	// explicit click → IdP. Same end result, predictable UX.

	// Handle OIDC/Discord callback fallback.
	// The primary success path is now: backend redirects to /?oidc=success, AuthContext
	// validates the cookie via /auth/profile and strips the query. This handler exists
	// only for legacy links (/login?oidc=success) and for surfacing ?error= messages.
	useEffect(() => {
		if (oidcProcessed) {
			return;
		}

		const urlParams = new URLSearchParams(window.location.search);
		const oidcSuccess = urlParams.get("oidc");
		const oidcError = urlParams.get("error");
		const discordSuccess = urlParams.get("discord");

		if (discordTfa) clearDiscordLinkStarted();
		if (discordLinkStarted()) {
			if (oidcError || !signedIn) clearDiscordLinkStarted();
			if (!signedIn) {
				setError(DISCORD_SIGNED_OUT_TEXT);
				window.history.replaceState({}, document.title, "/login");
				setOidcProcessed(true);
				return;
			}
			if (oidcError) {
				setOidcProcessed(true);
				navigate(DISCORD_NOT_FINISHED_PATH, { replace: true });
				return;
			}
		}

		if (oidcError) {
			setError(decodeURIComponent(oidcError));
			window.history.replaceState({}, document.title, "/login");
			setOidcProcessed(true);
			return;
		}

		if (oidcSuccess === "success" || discordSuccess === "success") {
			setOidcProcessed(true);
			sessionStorage.removeItem("explicit_logout");
			// Client-side navigation preserves React state and avoids a second full
			// bootstrap. AuthContext's validateSession will detect the query param
			// on the next render and complete the flow.
			navigate("/", { replace: true });
		}
	}, [oidcProcessed, navigate, signedIn, discordTfa]);

	// Fetch latest release and social media stats
	useEffect(() => {
		// Only fetch if the setting allows it
		if (!showGithubVersionOnLogin) {
			return;
		}

		const abortController = new AbortController();
		let isMounted = true;

		const fetchData = async () => {
			try {
				// Try to get cached release data first
				const cachedRelease = localStorage.getItem("githubLatestRelease");
				const cacheTime = localStorage.getItem("githubReleaseCacheTime");
				const now = Date.now();

				let cacheUsable = false;
				if (cachedRelease && isMounted) {
					try {
						const parsed = JSON.parse(cachedRelease);
						if (isIsoDate(parsed?.publishedAt)) {
							setLatestRelease(parsed);
							cacheUsable = true;
						} else {
							localStorage.removeItem("githubLatestRelease");
						}
					} catch (_e) {
						localStorage.removeItem("githubLatestRelease");
					}
				}
				// Use cache if less than 1 hour old
				const shouldFetchFresh =
					!cacheUsable ||
					!cacheTime ||
					now - parseInt(cacheTime, 10) >= 3600000;

				// Fetch latest release from GitHub API (for release notes, published date, etc.)
				if (shouldFetchFresh) {
					try {
						const releaseResponse = await fetch(
							"https://api.github.com/repos/PatchMon/PatchMon/releases/latest",
							{
								headers: {
									Accept: "application/vnd.github.v3+json",
								},
								signal: abortController.signal,
							},
						);

						if (releaseResponse.ok && isMounted) {
							const data = await releaseResponse.json();
							const releaseInfo = {
								version: data.tag_name,
								name: data.name,
								publishedAt: data.published_at,
								body: releaseExcerpt(data.body),
							};

							setLatestRelease(releaseInfo);
							localStorage.setItem(
								"githubLatestRelease",
								JSON.stringify(releaseInfo),
							);
							localStorage.setItem("githubReleaseCacheTime", now.toString());
						}
					} catch (releaseError) {
						// Ignore abort errors
						if (releaseError.name === "AbortError") return;
						console.error("Failed to fetch release from GitHub:", releaseError);
						// Will use cached data if available
					}
				}
			} catch (error) {
				// Ignore abort errors
				if (error.name === "AbortError") return;

				console.error("Failed to fetch GitHub data:", error);
				// Set fallback data if nothing cached
				const cachedRelease = localStorage.getItem("githubLatestRelease");
				if (!cachedRelease && isMounted) {
					setLatestRelease({
						version: "v1.3.0",
						name: "Latest Release",
						publishedAt: "Recently",
						body: "Monitor and manage your Linux package updates",
					});
				}
			}
		};

		fetchData();

		return () => {
			isMounted = false;
			abortController.abort();
		};
	}, [showGithubVersionOnLogin]); // Run once on mount

	const finishLogin = () => {
		const options = discordTfa ? [{ replace: true }] : [];
		if (returnTo) {
			setLeaving(true);
			leaveForReturnTo(returnTo, ...options);
			return;
		}
		const destination =
			cameFromPortal.current && takePortalReauth() ? PORTAL_REAUTH_RETURN : "/";
		prefetchRoute(destination);
		markShellEntrance();
		if (!motionAllowed) {
			navigate(destination, ...options);
			return;
		}
		setLeaving(true);
		exitTimer.current = window.setTimeout(
			() => navigate(destination, ...options),
			LOGIN_EXIT_MS,
		);
	};

	const handleSubmit = async (e) => {
		e.preventDefault();
		if (leaving) return;
		setIsLoading(true);
		setError("");

		try {
			// Use the AuthContext login function which handles everything
			const result = await login(formData.username, formData.password);

			if (result.requiresTfa) {
				setRequiresTfa(true);
				setTfaUsername(formData.username);
				setTfaTicket(result.tfaTicket || "");
				setError("");
			} else if (result.success) {
				finishLogin();
			} else {
				setError(result.error || "Login failed");
			}
		} catch (err) {
			// Check for CORS/network errors first
			if (isCorsError(err)) {
				setError(
					"CORS_ORIGIN mismatch - please set your URL in your environment variable",
				);
			} else if (
				err.name === "TypeError" &&
				err.message?.includes("Failed to fetch")
			) {
				setError(
					"CORS_ORIGIN mismatch - please set your URL in your environment variable",
				);
			} else {
				setError(err.response?.data?.error || "Login failed");
			}
		} finally {
			setIsLoading(false);
		}
	};

	const handleSignupSubmit = async (e) => {
		e.preventDefault();
		if (leaving) return;
		const atError = usernameAtError(formData.username);
		if (atError) {
			setError(atError);
			return;
		}
		const mailError = emailError(formData.email);
		if (mailError) {
			setError(mailError);
			return;
		}
		setIsLoading(true);
		setError("");

		try {
			const response = await authAPI.signup(
				formData.username,
				formData.email,
				formData.password,
				formData.firstName,
				formData.lastName,
			);
			if (response.data?.token) {
				// Update AuthContext state and localStorage
				setAuthState(response.data.token, response.data.user);

				// Redirect to dashboard
				finishLogin();
			} else {
				setError("Signup failed - invalid response");
			}
		} catch (err) {
			console.error("Signup error:", err);
			if (isCorsError(err)) {
				setError(
					"CORS_ORIGIN mismatch - please set your URL in your environment variable",
				);
			} else if (
				err.name === "TypeError" &&
				err.message?.includes("Failed to fetch")
			) {
				setError(
					"CORS_ORIGIN mismatch - please set your URL in your environment variable",
				);
			} else {
				const errorMessage =
					err.response?.data?.error ||
					(err.response?.data?.errors && err.response.data.errors.length > 0
						? err.response.data.errors.map((e) => e.msg).join(", ")
						: err.message || "Signup failed");
				setError(errorMessage);
			}
		} finally {
			setIsLoading(false);
		}
	};

	const handleTfaSubmit = async (e) => {
		e.preventDefault();
		if (leaving) return;
		setIsLoading(true);
		setError("");

		try {
			const response = await authAPI.verifyTfa(
				tfaUsername,
				tfaData.token,
				tfaData.remember_me,
				tfaTicket,
			);

			if (response.data?.token) {
				// Update AuthContext with the new authentication state
				setAuthState(response.data.token, response.data.user);

				// Redirect to dashboard
				finishLogin();
			} else {
				setError("TFA verification failed - invalid response");
			}
		} catch (err) {
			console.error("TFA verification error:", err);
			if (isCorsError(err)) {
				setError(
					"CORS_ORIGIN mismatch - please set your URL in your environment variable",
				);
			} else if (
				err.name === "TypeError" &&
				err.message?.includes("Failed to fetch")
			) {
				setError(
					"CORS_ORIGIN mismatch - please set your URL in your environment variable",
				);
			} else {
				const errorMessage =
					err.response?.data?.error || err.message || "TFA verification failed";
				setError(errorMessage);
			}
			// Clear the token input for security (preserve remember_me preference)
			setTfaData((prev) => ({ ...prev, token: "" }));

			// The ticket is spent on the first attempt whatever the outcome, so a
			// retry here can only fail. Only reset when the server answered: a
			// network failure means the ticket is still good.
			if (err.response) {
				leaveTfa();
				const said = [403, 429].includes(err.response.status)
					? err.response.data?.error || err.response.data?.message
					: null;
				setError(said || "Your sign-in attempt expired. Please sign in again.");
			}
		} finally {
			setIsLoading(false);
		}
	};

	const handleInputChange = (e) => {
		setFormData({
			...formData,
			[e.target.name]: e.target.value,
		});
	};

	const handleTfaInputChange = (e) => {
		const { name, value, type, checked } = e.target;
		setTfaData({
			...tfaData,
			[name]:
				type === "checkbox"
					? checked
					: value
							.toUpperCase()
							.replace(/[^A-Z0-9]/g, "")
							.slice(0, 6),
		});
		// Clear error when user starts typing
		if (error) {
			setError("");
		}
	};

	const handleBackToLogin = () => {
		leaveTfa();
		setError("");
	};

	const portalSetup =
		portalSetupFlag || settings?.portal?.canBypassWelcome === true;
	const localAuthShown =
		oidcConfigLoaded &&
		portalConfigLoaded &&
		!oidcConfig.disableLocalAuth &&
		!portalSetup;
	const oidcShown = oidcConfig.enabled && !portalSetup;

	const toggleMode = () => {
		// Only allow signup mode if signup is enabled
		if (!signupEnabled && !isSignupMode) {
			return; // Don't allow switching to signup if disabled
		}
		setIsSignupMode(!isSignupMode);
		setFormData({
			username: "",
			email: "",
			password: "",
			firstName: "",
			lastName: "",
		});
		setError("");
	};

	const showBothVersions = isUpdateAvailable(
		currentVersion,
		latestRelease?.version,
	);

	return (
		<div
			className="min-h-screen relative flex bg-secondary-900 overflow-hidden"
			data-login-leaving={leaving || undefined}
		>
			{isGlass ? (
				<AmbientBackground />
			) : (
				<>
					{/* Static triangle mesh background */}
					<div
						aria-hidden="true"
						className="patchmon-mesh-bg absolute inset-0 w-full h-full"
					/>
					<div
						aria-hidden="true"
						className="absolute inset-0 bg-gradient-to-br from-black/30 to-black/50 pointer-events-none"
					/>
				</>
			)}

			{/* Left side - Info Panel (hidden on mobile or when GitHub version is disabled) */}
			{showGithubVersionOnLogin && (
				<div className="login-exit hidden lg:flex lg:w-1/2 xl:w-3/5 relative z-10">
					<div className="flex flex-col justify-between text-white p-12 h-full w-full">
						<div className="flex-1 flex flex-col justify-center items-start max-w-xl mx-auto">
							<div className="space-y-6">
								<div>
									<img
										src="/assets/logo_dark_default.png"
										alt="PatchMon"
										className="h-16 mb-4"
									/>
									<p className="text-sm text-blue-200 font-medium tracking-wide uppercase">
										Linux Patch Management
									</p>
								</div>

								{showGithubVersionOnLogin && latestRelease ? (
									<div className="space-y-4 bg-black/20 backdrop-blur-sm rounded-lg p-6 border border-white/10">
										<div className="flex items-center gap-3">
											<div className="flex items-center gap-2">
												{(() => {
													// Only show "Update Available" when latest is strictly newer
													// than installed. Shared with the server's comparison so an
													// edge build (2.0.3-rc.61) correctly reads as older than the
													// 2.0.3 release rather than equal to it.
													if (
														isUpdateAvailable(
															currentVersion,
															latestRelease.version,
														)
													) {
														return (
															<>
																<div className="w-2 h-2 bg-amber-400 rounded-full animate-pulse" />
																<span className="text-amber-300 text-sm font-semibold">
																	Update Available
																</span>
															</>
														);
													}
													if (
														currentVersion &&
														latestRelease.version &&
														compareVersions(
															currentVersion,
															latestRelease.version,
														) === 0
													) {
														return (
															<>
																<div className="w-2 h-2 bg-green-400 rounded-full animate-pulse" />
																<span className="text-green-300 text-sm font-semibold">
																	You&apos;re on Latest
																</span>
															</>
														);
													}
													// installed version unknown - fall back to neutral label
													return (
														<>
															<div className="w-2 h-2 bg-green-400 rounded-full animate-pulse" />
															<span className="text-green-300 text-sm font-semibold">
																Latest Release
															</span>
														</>
													);
												})()}
											</div>
											{!showBothVersions && (
												<span className="text-2xl font-bold text-white">
													{latestRelease.version}
												</span>
											)}
										</div>

										{showBothVersions && (
											<dl className="grid grid-cols-2 gap-4">
												<div>
													<dt className="text-sm text-gray-300">
														Installed version
													</dt>
													<dd className="text-2xl font-bold text-white break-words">
														{withVersionPrefix(currentVersion)}
													</dd>
												</div>
												<div>
													<dt className="text-sm text-gray-300">
														Latest version
													</dt>
													<dd className="text-2xl font-bold text-white break-words">
														{withVersionPrefix(latestRelease.version)}
													</dd>
												</div>
											</dl>
										)}

										{latestRelease.name &&
											!nameRepeatsVersion(
												latestRelease.version,
												latestRelease.name,
											) && (
												<h3 className="text-lg font-semibold text-white">
													{latestRelease.name}
												</h3>
											)}

										<div className="flex items-center gap-2 text-sm text-gray-300">
											<svg
												className="w-4 h-4"
												fill="none"
												stroke="currentColor"
												viewBox="0 0 24 24"
												aria-label="Release date"
											>
												<title>Release date</title>
												<path
													strokeLinecap="round"
													strokeLinejoin="round"
													strokeWidth={2}
													d="M8 7V3m8 4V3m-9 8h10M5 21h14a2 2 0 002-2V7a2 2 0 00-2-2H5a2 2 0 00-2 2v12a2 2 0 002 2z"
												/>
											</svg>
											<span>
												Released{" "}
												{formatReleaseDate(
													latestRelease.publishedAt,
													getGlobalTimezone(),
												)}
											</span>
										</div>

										{latestRelease.body && (
											<p className="text-sm text-gray-300 leading-relaxed line-clamp-3">
												{latestRelease.body}
											</p>
										)}

										<a
											href="https://github.com/PatchMon/PatchMon/releases/latest"
											target="_blank"
											rel="noopener noreferrer"
											className="inline-flex items-center gap-2 text-sm text-blue-300 hover:text-blue-200 transition-colors font-medium"
										>
											View Release Notes
											<svg
												className="w-4 h-4"
												fill="none"
												stroke="currentColor"
												viewBox="0 0 24 24"
												aria-label="External link"
											>
												<title>External link</title>
												<path
													strokeLinecap="round"
													strokeLinejoin="round"
													strokeWidth={2}
													d="M10 6H6a2 2 0 00-2 2v10a2 2 0 002 2h10a2 2 0 002-2v-4M14 4h6m0 0v6m0-6L10 14"
												/>
											</svg>
										</a>
									</div>
								) : showGithubVersionOnLogin ? (
									<div className="space-y-4 bg-black/20 backdrop-blur-sm rounded-lg p-6 border border-white/10">
										<div className="animate-pulse space-y-3">
											<div className="h-6 bg-white/20 rounded w-3/4" />
											<div className="h-4 bg-white/20 rounded w-1/2" />
											<div className="h-4 bg-white/20 rounded w-full" />
										</div>
									</div>
								) : null}
							</div>
						</div>

						{/* Social Links Footer */}
						<div className="max-w-xl mx-auto w-full">
							<div className="border-t border-white/10 pt-6">
								<p className="text-sm text-gray-400 mb-4">Connect with us</p>
								<LoginCommunityLinks />
							</div>
						</div>
					</div>
				</div>
			)}

			{/* Right side - Login Form */}
			<div
				className={`${showGithubVersionOnLogin ? "flex-1" : "w-full"} flex items-center justify-center py-12 px-4 sm:px-6 lg:px-8 relative z-10`}
			>
				<div
					className={`login-exit max-w-md w-full space-y-8 rounded-2xl shadow-2xl p-8 lg:p-10 ${
						isGlass
							? "bg-white/85 dark:bg-secondary-900/65 backdrop-blur-xl backdrop-saturate-150 ring-1 ring-white/50 dark:ring-white/10 motion-pop"
							: "bg-white dark:bg-secondary-900"
					}`}
				>
					<div>
						<div className="mx-auto h-16 w-16 flex items-center justify-center">
							<img
								src={`${resolveLogoPath(settings?.favicon, "favicon")}?v=${
									settings?.updated_at
										? new Date(settings.updated_at).getTime()
										: Date.now()
								}`}
								alt="PatchMon Logo"
								className="h-16 w-16"
								onError={(e) => {
									e.target.src = `/assets/logo_square_default.svg?v=${Date.now()}`;
								}}
							/>
						</div>
						<h2 className="mt-6 text-center text-3xl font-extrabold text-secondary-900 dark:text-secondary-100">
							{isSignupMode ? "Create PatchMon Account" : "Sign in to PatchMon"}
						</h2>
						<p className="mt-2 text-center text-sm text-secondary-600 dark:text-white">
							Monitor and manage your Linux package updates
						</p>
					</div>

					{!requiresTfa ? (
						<form
							className="mt-8 space-y-6"
							onSubmit={isSignupMode ? handleSignupSubmit : handleSubmit}
						>
							{oidcConfig.passwordFallback && (
								<div className="p-3 rounded-md bg-warning-50 dark:bg-warning-900/20 border border-warning-200 dark:border-warning-800">
									<p className="text-sm text-warning-800 dark:text-warning-200">
										Single sign-on is unreachable. Only superadmins with
										two-factor authentication can sign in with a password until
										it is back.
									</p>
								</div>
							)}
							{portalSetup && (
								<div className="p-3 rounded-md bg-primary-50 dark:bg-primary-900/20 border border-primary-200 dark:border-primary-800">
									<p className="text-sm text-primary-800 dark:text-primary-200">
										This PatchMon instance is new. The person who signed up for
										it sets it up by signing in with their PatchMon account.
									</p>
								</div>
							)}
							{/* Only show form fields if local auth is not disabled */}
							{localAuthShown && (
								<div className="space-y-4">
									<div>
										<label
											htmlFor={usernameId}
											className="block text-sm font-medium text-secondary-900 dark:text-secondary-100"
										>
											{isSignupMode ? "Username" : "Username or Email"}
										</label>
										<div className="mt-1 relative">
											<input
												id={usernameId}
												name="username"
												type="text"
												required
												// biome-ignore lint/a11y/noAutofocus: sign-in is the page's only purpose and this is its first field
												autoFocus
												value={formData.username}
												onChange={handleInputChange}
												className="appearance-none rounded-md relative block w-full pl-10 pr-3 py-2 border border-secondary-300 dark:border-secondary-600 bg-white dark:bg-secondary-800 placeholder-secondary-500 dark:placeholder-secondary-400 text-secondary-900 dark:text-white focus:outline-none focus:ring-primary-500 focus:border-primary-500 focus:z-10 sm:text-sm"
												placeholder={
													isSignupMode
														? "Enter your username"
														: "Enter your username or email"
												}
											/>
											<div className="absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none z-20 flex items-center">
												<User size={20} color="#64748b" strokeWidth={2} />
											</div>
										</div>
									</div>

									{isSignupMode && (
										<>
											<div className="grid grid-cols-1 md:grid-cols-2 gap-4">
												<div>
													<label
														htmlFor={firstNameId}
														className="block text-sm font-medium text-secondary-900 dark:text-secondary-100"
													>
														First Name
													</label>
													<div className="mt-1 relative">
														<div className="absolute inset-y-0 left-0 pl-3 flex items-center pointer-events-none">
															<User className="h-5 w-5 text-secondary-400" />
														</div>
														<input
															id={firstNameId}
															name="firstName"
															type="text"
															required
															value={formData.firstName}
															onChange={handleInputChange}
															className="appearance-none rounded-md relative block w-full pl-10 pr-3 py-2 border border-secondary-300 dark:border-secondary-600 bg-white dark:bg-secondary-800 placeholder-secondary-500 dark:placeholder-secondary-400 text-secondary-900 dark:text-white focus:outline-none focus:ring-primary-500 focus:border-primary-500 focus:z-10 sm:text-sm"
															placeholder="Enter your first name"
														/>
													</div>
												</div>
												<div>
													<label
														htmlFor={lastNameId}
														className="block text-sm font-medium text-secondary-900 dark:text-secondary-100"
													>
														Last Name
													</label>
													<div className="mt-1 relative">
														<div className="absolute inset-y-0 left-0 pl-3 flex items-center pointer-events-none">
															<User className="h-5 w-5 text-secondary-400" />
														</div>
														<input
															id={lastNameId}
															name="lastName"
															type="text"
															required
															value={formData.lastName}
															onChange={handleInputChange}
															className="appearance-none rounded-md relative block w-full pl-10 pr-3 py-2 border border-secondary-300 dark:border-secondary-600 bg-white dark:bg-secondary-800 placeholder-secondary-500 dark:placeholder-secondary-400 text-secondary-900 dark:text-white focus:outline-none focus:ring-primary-500 focus:border-primary-500 focus:z-10 sm:text-sm"
															placeholder="Enter your last name"
														/>
													</div>
												</div>
											</div>
											<div>
												<label
													htmlFor={emailId}
													className="block text-sm font-medium text-secondary-900 dark:text-secondary-100"
												>
													Email
												</label>
												<div className="mt-1 relative">
													<input
														id={emailId}
														name="email"
														type="email"
														required
														value={formData.email}
														onChange={handleInputChange}
														className="appearance-none rounded-md relative block w-full pl-10 pr-3 py-2 border border-secondary-300 dark:border-secondary-600 bg-white dark:bg-secondary-800 placeholder-secondary-500 dark:placeholder-secondary-400 text-secondary-900 dark:text-white focus:outline-none focus:ring-primary-500 focus:border-primary-500 focus:z-10 sm:text-sm"
														placeholder="Enter your email"
													/>
													<div className="absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none z-20 flex items-center">
														<Mail size={20} color="#64748b" strokeWidth={2} />
													</div>
												</div>
											</div>
										</>
									)}

									<div>
										<label
											htmlFor={passwordId}
											className="block text-sm font-medium text-secondary-900 dark:text-secondary-100"
										>
											Password
										</label>
										<div className="mt-1 relative">
											<input
												id={passwordId}
												name="password"
												type={showPassword ? "text" : "password"}
												required
												value={formData.password}
												onChange={handleInputChange}
												className="appearance-none rounded-md relative block w-full pl-10 pr-10 py-2 border border-secondary-300 dark:border-secondary-600 bg-white dark:bg-secondary-800 placeholder-secondary-500 dark:placeholder-secondary-400 text-secondary-900 dark:text-white focus:outline-none focus:ring-primary-500 focus:border-primary-500 focus:z-10 sm:text-sm"
												placeholder="Enter your password"
											/>
											<div className="absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none z-20 flex items-center">
												<Lock size={20} color="#64748b" strokeWidth={2} />
											</div>
											<div className="absolute right-3 top-1/2 -translate-y-1/2 z-20 flex items-center">
												<button
													type="button"
													onClick={() => setShowPassword(!showPassword)}
													className="bg-transparent border-none cursor-pointer p-1 flex items-center justify-center"
												>
													{showPassword ? (
														<EyeOff size={20} color="#64748b" strokeWidth={2} />
													) : (
														<Eye size={20} color="#64748b" strokeWidth={2} />
													)}
												</button>
											</div>
										</div>
									</div>
								</div>
							)}

							{error && (
								<div className="bg-danger-50 border border-danger-200 rounded-md p-3">
									<div className="flex">
										<AlertCircle size={20} color="#dc2626" strokeWidth={2} />
										<div className="ml-3">
											<p className="text-sm text-danger-700">{error}</p>
										</div>
									</div>
								</div>
							)}

							{/* Only show local auth form if not disabled by OIDC config */}
							{localAuthShown && (
								<div>
									<button
										type="submit"
										disabled={isLoading || leaving}
										className="btn-primary w-full disabled:opacity-50 disabled:cursor-not-allowed"
									>
										{isLoading ? (
											<div className="flex items-center">
												<div className="animate-spin rounded-full h-4 w-4 border-b-2 border-white mr-2"></div>
												{isSignupMode ? "Creating account..." : "Signing in..."}
											</div>
										) : isSignupMode ? (
											"Create Account"
										) : (
											"Sign in"
										)}
									</button>
								</div>
							)}

							{/* SSO Login Button */}
							{(oidcShown || portalEnabled) && (
								<div className={localAuthShown ? "mt-4" : ""}>
									{localAuthShown &&
										(isGlass ? (
											<div className="flex items-center gap-3 text-sm text-secondary-500 dark:text-secondary-300">
												<div className="flex-1 border-t border-secondary-300 dark:border-white/15" />
												or
												<div className="flex-1 border-t border-secondary-300 dark:border-white/15" />
											</div>
										) : (
											<div className="relative">
												<div className="absolute inset-0 flex items-center">
													<div className="w-full border-t border-secondary-300 dark:border-secondary-600"></div>
												</div>
												<div className="relative flex justify-center text-sm">
													<span className="px-2 bg-white dark:bg-secondary-900 text-secondary-500">
														or
													</span>
												</div>
											</div>
										))}

									{portalEnabled && (
										<button
											onClick={() => {
												sessionStorage.removeItem("explicit_logout");
												window.location.href = PORTAL_LOGIN_URL;
											}}
											className={`btn-outline w-full gap-2 ${localAuthShown ? "mt-4" : ""}`}
											type="button"
										>
											<img
												src="/assets/logo_square_default.svg"
												alt=""
												className="h-5 w-5"
											/>
											{PORTAL_BUTTON_TEXT}
										</button>
									)}

									{oidcShown && (
										<button
											onClick={() => {
												sessionStorage.removeItem("explicit_logout");
												window.location.href = `/api/v1/auth/oidc/login${returnTo ? `?return_to=${encodeURIComponent(returnTo)}` : ""}`;
											}}
											className={`btn-outline w-full ${localAuthShown || portalEnabled ? "mt-4" : ""}`}
											type="button"
										>
											{oidcConfig.buttonText || "Login with SSO"}
										</button>
									)}
								</div>
							)}

							{discordConfig.enabled && !portalSetup && (
								<div className="mt-4">
									<button
										onClick={() => {
											sessionStorage.removeItem("explicit_logout");
											window.location.href = `/api/v1/auth/discord/login${returnTo ? `?return_to=${encodeURIComponent(returnTo)}` : ""}`;
										}}
										className="w-full flex items-center justify-center gap-2 py-2 px-4 rounded-md shadow-sm text-sm font-medium text-white hover:opacity-90 focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-[#5865F2]"
										style={{ backgroundColor: "#5865F2" }}
										type="button"
									>
										<DiscordIcon className="h-5 w-5" />
										{discordConfig.buttonText || "Login with Discord"}
									</button>
								</div>
							)}

							{localAuthShown &&
								signupEnabled &&
								!oidcConfig.passwordFallback && (
									<div className="text-center">
										<p className="text-sm text-secondary-700 dark:text-white">
											{isSignupMode
												? "Already have an account?"
												: "Don't have an account?"}{" "}
											<button
												type="button"
												onClick={toggleMode}
												className="font-medium text-primary-600 hover:text-primary-500 dark:text-primary-400 dark:hover:text-primary-300 focus:outline-none focus:underline"
											>
												{isSignupMode ? "Sign in" : "Sign up"}
											</button>
										</p>
									</div>
								)}
						</form>
					) : (
						<form className="mt-8 space-y-6" onSubmit={handleTfaSubmit}>
							<div className="text-center">
								<div className="mx-auto h-16 w-16 flex items-center justify-center">
									<img
										src={`${resolveLogoPath(settings?.favicon, "favicon")}?v=${
											settings?.updated_at
												? new Date(settings.updated_at).getTime()
												: Date.now()
										}`}
										alt="PatchMon Logo"
										className="h-16 w-16"
										onError={(e) => {
											e.target.src = `/assets/logo_square_default.svg?v=${Date.now()}`;
										}}
									/>
								</div>
								<h3 className="mt-4 text-lg font-medium text-secondary-900 dark:text-secondary-100">
									Two-Factor Authentication
								</h3>
								<p className="mt-2 text-sm text-secondary-600 dark:text-white">
									Enter the code from your authenticator app, or use a backup
									code
								</p>
							</div>

							<div>
								<label
									htmlFor={tokenId}
									className="block text-sm font-medium text-secondary-900 dark:text-secondary-100"
								>
									Verification Code
								</label>
								<div className="mt-1">
									<input
										id={tokenId}
										name="token"
										type="text"
										required
										value={tfaData.token}
										onChange={handleTfaInputChange}
										className="appearance-none rounded-md relative block w-full px-3 py-2 border border-secondary-300 dark:border-secondary-600 bg-white dark:bg-secondary-800 placeholder-secondary-500 dark:placeholder-secondary-400 text-secondary-900 dark:text-white focus:outline-none focus:ring-primary-500 focus:border-primary-500 focus:z-10 sm:text-sm text-center text-lg font-mono tracking-widest uppercase"
										placeholder="Enter code"
										maxLength="6"
										pattern="[A-Z0-9]{6}"
									/>
								</div>
								<p className="mt-1 text-xs text-secondary-500 dark:text-white">
									Enter a 6-digit TOTP code or a 6-character backup code
								</p>
							</div>

							<Toggle
								id={rememberMeId}
								checked={tfaData.remember_me}
								onChange={(value) =>
									setTfaData((prev) => ({ ...prev, remember_me: value }))
								}
								label="Remember me on this computer"
								description="Skip two-factor authentication on this computer for 30 days"
							/>

							{error && (
								<div className="bg-danger-50 border border-danger-200 rounded-md p-3">
									<div className="flex">
										<AlertCircle size={20} color="#dc2626" strokeWidth={2} />
										<div className="ml-3">
											<p className="text-sm text-danger-700">{error}</p>
										</div>
									</div>
								</div>
							)}

							<div className="space-y-3">
								<button
									type="submit"
									disabled={isLoading || leaving || tfaData.token.length !== 6}
									className="btn-primary w-full disabled:opacity-50 disabled:cursor-not-allowed"
								>
									{isLoading ? (
										<div className="flex items-center">
											<div className="animate-spin rounded-full h-4 w-4 border-b-2 border-white mr-2"></div>
											Verifying...
										</div>
									) : (
										"Verify Code"
									)}
								</button>

								<button
									type="button"
									onClick={handleBackToLogin}
									className="btn-outline w-full gap-2"
								>
									<ArrowLeft
										size={16}
										className="text-secondary-700 dark:text-secondary-200"
										strokeWidth={2}
									/>
									Back to Login
								</button>
							</div>
						</form>
					)}
				</div>
			</div>
		</div>
	);
};

export default Login;
