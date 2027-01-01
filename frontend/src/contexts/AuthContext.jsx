import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
	createContext,
	useCallback,
	useContext,
	useEffect,
	useRef,
	useState,
} from "react";
import { flushSync } from "react-dom";
import { AUTH_PHASES, isAuthPhase } from "../constants/authPhases";
import { isClientUser } from "../ee/msp/clientUser";
import { mspMeQuery } from "../ee/msp/mspApi";
import { licenseEntitlementsQuery } from "../queries/pageQueries";
import { clearAccountLinkMarkers } from "../utils/accountLink";
import { isCorsError } from "../utils/api";
import { clearDiscordLinkStarted } from "../utils/discordLink";
import { clearWaitingClaim } from "../utils/licenceClaimHandoff";
import { clearSignup } from "../utils/licenceSignup";
import {
	ACCOUNT_LINK_QUERY_KEY,
	LICENSE_QUERY_KEY,
	moduleStatePresent,
} from "../utils/license";
import { clearPortalReauth } from "../utils/portalAssertion";
import { stopOpening } from "../utils/portalOpen";
import {
	registerPrefetchClientMode,
	registerPrefetchPermissions,
	registerPrefetchUser,
} from "../utils/routePrefetch";
import { fetchWithSessionRefresh } from "../utils/sessionRefresh";
import { storedUserId, userIdIn } from "../utils/storedUser";
import { clearTicketDrafts, stopSends } from "../utils/ticketDrafts";

// Development-only logging to prevent error details exposure in production
const isDev = import.meta.env.DEV;
const devLog = (...args) => isDev && console.log(...args);
const _devError = (...args) => isDev && console.error(...args);

export const AuthContext = createContext();

const needsAccountSetup = (u) =>
	!!(u?.tfa_enrolment_required || u?.password_change_required);

export const useAuth = () => {
	const context = useContext(AuthContext);
	if (!context) {
		throw new Error("useAuth must be used within an AuthProvider");
	}
	return context;
};

export const useAuthOptional = () => useContext(AuthContext);

export const AuthProvider = ({ children }) => {
	const queryClient = useQueryClient();
	const [user, setUser] = useState(null);
	const [token, setToken] = useState(null);
	const [permissions, setPermissions] = useState(null);
	// Multi-context (tenant) info from GET /api/v1/me/context. Drives per-module feature flags
	// so the UI hides nav entries, settings panels, and buttons for disabled modules instead
	// of letting users click into 403 responses.
	// Shape: { modules: "core,patching,..." | "*", host: string, slug: string, multi_context: bool }
	// Default to wildcard so single-context (self-hosted) deployments show every feature.
	const [tenant, setTenant] = useState({
		modules: "*",
		host: "",
		slug: "",
		multi_context: false,
	});
	const [needsFirstTimeSetup, setNeedsFirstTimeSetup] = useState(false);
	const [firstTimeWizardActive, setFirstTimeWizardActive] = useState(false);
	// When non-null, setup check failed (backend/DB down or rate limited) - do not show first-time setup
	const [setupCheckError, setSetupCheckError] = useState(null);

	// Authentication state machine phases
	const [authPhase, setAuthPhase] = useState(AUTH_PHASES.INITIALISING);
	const [permissionsLoading, setPermissionsLoading] = useState(false);

	useEffect(() => {
		registerPrefetchPermissions(permissions);
	}, [permissions]);

	const clientUser = isClientUser(user);
	useEffect(() => {
		registerPrefetchClientMode(clientUser);
	}, [clientUser]);

	const cacheOwner = useRef(null);
	const claimCache = useCallback(
		(next) => {
			const previous = cacheOwner.current;
			cacheOwner.current = next;
			if (!previous) return;
			if (previous.id === next?.id && previous.role === next?.role) return;
			if (
				previous.id !== next?.id ||
				isClientUser(previous) ||
				isClientUser(next)
			)
				queryClient.clear();
		},
		[queryClient],
	);

	const userId = user?.id;
	const lastUserId = useRef(null);
	useEffect(() => {
		if (!userId) return;
		if (lastUserId.current && lastUserId.current !== userId) {
			clearTicketDrafts();
		}
		lastUserId.current = userId;
	}, [userId]);
	useEffect(() => {
		if (!userId) return undefined;
		registerPrefetchUser(userId);
		return () => {
			stopOpening();
			registerPrefetchUser(null);
			queryClient.removeQueries({
				queryKey: [...ACCOUNT_LINK_QUERY_KEY, userId],
			});
		};
	}, [userId, queryClient]);

	// Define functions first
	const fetchPermissions = useCallback(async (authToken) => {
		try {
			setPermissionsLoading(true);
			const fetchOptions = {
				credentials: "include", // Include cookies for httpOnly token
			};
			// Add Authorization header if token provided (backward compatibility)
			if (authToken) {
				fetchOptions.headers = {
					Authorization: `Bearer ${authToken}`,
				};
			}
			const response = await fetchWithSessionRefresh(
				"/api/v1/permissions/user-permissions",
				fetchOptions,
			);

			if (response.ok) {
				const data = await response.json();
				registerPrefetchPermissions(data);
				setPermissions(data);
				return data;
			} else {
				console.error("Failed to fetch permissions");
				return null;
			}
		} catch (error) {
			console.error("Error fetching permissions:", error);
			return null;
		} finally {
			setPermissionsLoading(false);
		}
	}, []);

	const refreshPermissions = useCallback(async () => {
		// Use token from state or rely on cookies
		const updatedPermissions = await fetchPermissions(token);
		return updatedPermissions;
	}, [token, fetchPermissions]);

	const fetchTenantContext = useCallback(async (authToken) => {
		try {
			const fetchOptions = { credentials: "include" };
			if (authToken) {
				fetchOptions.headers = { Authorization: `Bearer ${authToken}` };
			}
			const response = await fetchWithSessionRefresh(
				"/api/v1/me/context",
				fetchOptions,
			);
			if (response.ok) {
				const data = await response.json();
				if (data?.tenant) {
					setTenant({
						modules:
							typeof data.tenant.modules === "string" && data.tenant.modules
								? data.tenant.modules
								: "*",
						host: data.tenant.host || "",
						slug: data.tenant.slug || "",
						multi_context: !!data.tenant.multi_context,
						workspace: data.workspace === true,
					});
				}
				return data;
			}
		} catch (error) {
			devLog("fetchTenantContext failed:", error);
		}
		return null;
	}, []);

	// Listen for 401 session-expired from API interceptor - clear auth state so React Router navigates to login
	// (avoids hard redirect race that could trigger ErrorBoundary "Something went wrong")
	useEffect(() => {
		const handleSessionExpired = () => {
			setToken(null);
			setUser(null);
			setPermissions(null);
			setTenant({ modules: "*", host: "", slug: "", multi_context: false });
			queryClient.removeQueries({ queryKey: LICENSE_QUERY_KEY });
			stopSends();
			stopOpening();
			localStorage.removeItem("token");
			localStorage.removeItem("user");
			setAuthPhase((phase) =>
				isAuthPhase.accountSetupRequired(phase) ? AUTH_PHASES.READY : phase,
			);
		};
		window.addEventListener("auth:session-expired", handleSessionExpired);
		return () =>
			window.removeEventListener("auth:session-expired", handleSessionExpired);
	}, [queryClient]);

	// Initialize auth state - validate session via API (cookies) or localStorage.
	// Only runs once on mount to prevent re-validation (and loading flash) on every navigation.
	useEffect(() => {
		const abortController = new AbortController();

		const validateSession = async () => {
			// Read pathname at call time (not as a dependency) to avoid re-running on navigation
			const onLoginPage = window.location.pathname === "/login";
			const hasStoredUser = !!localStorage.getItem("user");

			// Detect fresh OIDC/Discord SSO return. Backend sets HttpOnly auth cookies then 302s
			// to /?oidc=success (or /?discord=success). We want to ALWAYS validate the cookie here
			// even on /login (the old short-circuit below) so the user goes straight to the app
			// without a Login-mount flash or a second full-page reload.
			const urlParams = new URLSearchParams(window.location.search);
			const ssoReturn =
				urlParams.get("oidc") === "success" ||
				urlParams.get("discord") === "success" ||
				urlParams.get("portal") === "success";

			// Strip the SSO marker from the URL IMMEDIATELY (before any fetch fires) so it
			// cannot leak via Referer headers to cross-origin requests (avatar URLs, GitHub
			// API on login, analytics, etc.). The flag isn't a secret, but stripping one-time
			// flow params ASAP is the right default.
			if (ssoReturn) {
				try {
					sessionStorage.removeItem("explicit_logout");
					// Legacy callers that land on /login?oidc=success need to be forwarded
					// to /. history.replaceState alone won't change the React Router view,
					// so use location.replace. The primary flow lands on /?oidc=success and
					// never hits this branch.
					if (onLoginPage) {
						window.location.replace("/");
						return;
					}
					window.history.replaceState(
						{},
						document.title,
						window.location.pathname + window.location.hash,
					);
				} catch (_e) {
					// history API unavailable — no-op, continue validation.
				}
			}

			if (onLoginPage && !hasStoredUser && !ssoReturn) {
				localStorage.removeItem("token");
				setSetupCheckError(null);
				setAuthPhase(AUTH_PHASES.CHECKING_SETUP);
				return;
			}

			try {
				// First, try to validate via API using httpOnly cookies
				const response = await fetchWithSessionRefresh("/api/v1/auth/profile", {
					credentials: "include",
					signal: abortController.signal,
				});

				if (response.ok) {
					const data = await response.json();
					claimCache(data.user);
					if (!abortController.signal.aborted && needsAccountSetup(data.user)) {
						setUser(data.user);
						setAuthPhase(AUTH_PHASES.ACCOUNT_SETUP_REQUIRED);
						return;
					}
					if (!abortController.signal.aborted) {
						setUser(data.user);
						// UI-cache only — NEVER trust localStorage.user as an authority for
						// auth state or permissions. The HttpOnly `token` cookie validated
						// by /auth/profile is the single source of truth. We persist the
						// profile here (mirroring password login) so the onLoginPage
						// short-circuit at the top of this effect doesn't re-fire for
						// cookie-only (OIDC/Discord) sessions on return visits, and so UI
						// elements that read user data can hydrate before the profile fetch
						// resolves on subsequent page loads. Token is NEVER stored here.
						try {
							localStorage.setItem(
								"user",
								JSON.stringify({
									...data.user,
									accepted_release_notes_versions:
										data.user.accepted_release_notes_versions || [],
								}),
							);
						} catch (_e) {
							// localStorage can throw in private mode / quota exceeded —
							// not fatal, auth still works via cookies + in-memory state.
						}
						// Fetch permissions and multi-context (tenant modules) in parallel
						// so module-gated nav items have their data before rendering.
						await Promise.all([fetchPermissions(), fetchTenantContext()]);
						setAuthPhase(AUTH_PHASES.READY);
					}
					return;
				} else {
					const errorData = await response.json().catch(() => ({}));
					devLog("Profile validation failed:", response.status, errorData);
					if (response.status >= 500 && !abortController.signal.aborted) {
						setSetupCheckError("session_unavailable");
						setAuthPhase(AUTH_PHASES.READY);
						return;
					}
				}
			} catch (error) {
				if (error.name === "AbortError") return;
				devLog("Profile validation exception:", error);
				devLog("Cookie-based auth failed:", error.message);
			}

			if (abortController.signal.aborted) return;

			// Clean up any stale token from localStorage (security measure)
			localStorage.removeItem("token");

			// If we hit this after an SSO return, the cookie never made it (e.g. SameSite
			// blocked, HTTPS mismatch, reverse-proxy stripped Set-Cookie). Surface a clear
			// error on the login page instead of silently looping. Use location.replace so
			// the router actually routes to /login (history.replaceState alone does not
			// trigger a route change). No back-button trap because we replace, not push.
			if (ssoReturn && !abortController.signal.aborted) {
				try {
					window.location.replace(
						"/login?error=Session+cookie+missing+-+check+HTTPS+and+proxy+configuration",
					);
					return;
				} catch (_e) {
					// no-op, fall through to setup-check
				}
			}

			// No valid session, check if setup is needed
			setSetupCheckError(null);
			setAuthPhase(AUTH_PHASES.CHECKING_SETUP);
		};

		validateSession();

		return () => abortController.abort();
	}, [fetchPermissions, fetchTenantContext, claimCache]); // eslint-disable-line react-hooks/exhaustive-deps

	const refetchUser = useCallback(async () => {
		try {
			const response = await fetchWithSessionRefresh("/api/v1/auth/profile", {
				credentials: "include",
			});
			if (response.ok) {
				const data = await response.json();
				claimCache(data.user);
				setUser(data.user);
				await Promise.all([fetchPermissions(), fetchTenantContext()]);
				return data.user;
			}
		} catch (error) {
			devLog("refetchUser failed:", error);
		}
		return null;
	}, [fetchPermissions, fetchTenantContext, claimCache]);

	const userChanged = useCallback(() => {
		stopOpening();
		clearTicketDrafts();
		queryClient.resetQueries({ queryKey: ACCOUNT_LINK_QUERY_KEY });
		return refetchUser();
	}, [queryClient, refetchUser]);

	// Another tab signing in as somebody else changes this tab's session cookie too.
	useEffect(() => {
		const reset = () => {
			stopOpening();
			queryClient.resetQueries({ queryKey: ACCOUNT_LINK_QUERY_KEY });
		};
		const belongsTo = (next) => {
			// After an expiry nobody is signed in here, but the drafts still belong to the last user.
			const known = userId ?? lastUserId.current;
			if (!next || !known || next === known) return;
			if (userId) userChanged();
			else clearTicketDrafts();
		};
		// A page kept for the back button misses the storage events sent meanwhile.
		const onPageShow = (event) => {
			if (!event.persisted) return;
			reset();
			belongsTo(storedUserId());
		};
		const onStorage = (event) => {
			if (event.key !== "user") return;
			const next = userIdIn(event.newValue);
			if (next !== userIdIn(event.oldValue)) reset();
			belongsTo(next);
		};
		window.addEventListener("storage", onStorage);
		window.addEventListener("pageshow", onPageShow);
		return () => {
			window.removeEventListener("storage", onStorage);
			window.removeEventListener("pageshow", onPageShow);
		};
	}, [queryClient, userChanged, userId]);

	const login = async (username, password) => {
		try {
			// Get or generate device ID for TFA remember-me
			let deviceId = localStorage.getItem("device_id");
			if (!deviceId) {
				if (typeof crypto !== "undefined" && crypto.randomUUID) {
					deviceId = crypto.randomUUID();
				} else {
					deviceId = "xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx".replace(
						/[xy]/g,
						(c) => {
							const r = (Math.random() * 16) | 0;
							const v = c === "x" ? r : (r & 0x3) | 0x8;
							return v.toString(16);
						},
					);
				}
				localStorage.setItem("device_id", deviceId);
			}

			const response = await fetch("/api/v1/auth/login", {
				method: "POST",
				headers: {
					"Content-Type": "application/json",
					"X-Device-ID": deviceId,
				},
				credentials: "include", // Include cookies for httpOnly token
				body: JSON.stringify({ username, password }),
			});

			const data = await response.json();

			if (response.ok) {
				// Check if TFA is required
				if (data.requiresTfa) {
					// tfaTicket proves the password was just verified; the
					// verify-tfa endpoint refuses to issue a session without it.
					return {
						success: true,
						requiresTfa: true,
						tfaTicket: data.tfaTicket,
					};
				}

				claimCache(data.user);
				if (data.tfaEnrolmentRequired || data.passwordChangeRequired) {
					setToken(data.token);
					setUser(data.user);
					setAuthPhase(AUTH_PHASES.ACCOUNT_SETUP_REQUIRED);
					return { success: true, accountSetupRequired: true };
				}

				// Regular successful login
				// Note: httpOnly cookies are set by the server for secure auth
				// localStorage is used for backward compatibility and UI state only
				setToken(data.token);
				setUser({
					...data.user,
					accepted_release_notes_versions:
						data.user.accepted_release_notes_versions || [],
				});
				// Store user info for session recovery (token stored in httpOnly cookie by server)
				// Note: Token is NOT stored in localStorage to prevent XSS attacks
				// The httpOnly cookie set by the server is used for authentication
				localStorage.setItem(
					"user",
					JSON.stringify({
						...data.user,
						accepted_release_notes_versions:
							data.user.accepted_release_notes_versions || [],
					}),
				);

				// Fetch user permissions and multi-context info after successful login.
				const [userPermissions] = await Promise.all([
					fetchPermissions(data.token),
					fetchTenantContext(data.token),
				]);
				if (userPermissions) {
					setPermissions(userPermissions);
				}

				// Note: User preferences will be automatically fetched by ColorThemeContext
				// when the component mounts, so no need to invalidate here

				return { success: true };
			} else {
				// Handle HTTP error responses (like 500 CORS errors)
				devLog("HTTP error response:", response.status, data);

				// Check if this is a CORS error based on the response data
				if (
					data.message?.includes("Not allowed by CORS") ||
					data.message?.includes("CORS") ||
					data.error?.includes("CORS")
				) {
					return {
						success: false,
						error:
							"CORS_ORIGIN mismatch - please set your URL in your environment variable",
					};
				}

				return { success: false, error: data.error || "Login failed" };
			}
		} catch (error) {
			devLog("Login error:", error);
			devLog("Error response:", error.response);
			devLog("Error message:", error.message);

			// Check for CORS/network errors first
			if (isCorsError(error)) {
				return {
					success: false,
					error:
						"CORS_ORIGIN mismatch - please set your URL in your environment variable",
				};
			}

			// Check for other network errors
			if (
				error.name === "TypeError" &&
				error.message?.includes("Failed to fetch")
			) {
				return {
					success: false,
					error:
						"CORS_ORIGIN mismatch - please set your URL in your environment variable",
				};
			}

			return { success: false, error: "Network error occurred" };
		}
	};

	const logout = async () => {
		try {
			stopOpening();
			clearTicketDrafts();
			sessionStorage.setItem("explicit_logout", "true");
			// Logout via API - server will clear httpOnly cookies
			await fetch("/api/v1/auth/logout", {
				method: "POST",
				credentials: "include", // Include cookies for auth
				headers: {
					...(token ? { Authorization: `Bearer ${token}` } : {}),
					"Content-Type": "application/json",
				},
			});
		} catch (error) {
			console.error("Logout error:", error);
		} finally {
			clearTicketDrafts();
			setToken(null);
			setUser(null);
			setPermissions(null);
			setTenant({ modules: "*", host: "", slug: "", multi_context: false });
			queryClient.removeQueries({ queryKey: LICENSE_QUERY_KEY });
			clearAccountLinkMarkers();
			clearWaitingClaim();
			clearSignup();
			clearPortalReauth();
			clearDiscordLinkStarted();
			localStorage.removeItem("token");
			localStorage.removeItem("user");
			setAuthPhase((phase) =>
				isAuthPhase.accountSetupRequired(phase) ? AUTH_PHASES.READY : phase,
			);
		}
	};

	const refreshAccountSetup = useCallback(async () => {
		try {
			const response = await fetchWithSessionRefresh("/api/v1/auth/profile", {
				credentials: "include",
			});
			if (!response.ok) return false;
			const data = await response.json();
			if (needsAccountSetup(data.user)) {
				setUser(data.user);
				return false;
			}
			setUser({
				...data.user,
				accepted_release_notes_versions:
					data.user.accepted_release_notes_versions || [],
			});
			try {
				localStorage.setItem(
					"user",
					JSON.stringify({
						...data.user,
						accepted_release_notes_versions:
							data.user.accepted_release_notes_versions || [],
					}),
				);
			} catch (_e) {
				// Not fatal: auth runs on cookies.
			}
			await Promise.all([fetchPermissions(), fetchTenantContext()]);
			setAuthPhase(AUTH_PHASES.READY);
			return true;
		} catch (error) {
			devLog("refreshAccountSetup failed:", error);
			return false;
		}
	}, [fetchPermissions, fetchTenantContext]);

	const updateProfile = async (profileData) => {
		try {
			const fetchOptions = {
				method: "PUT",
				headers: {
					"Content-Type": "application/json",
				},
				body: JSON.stringify(profileData),
				credentials: "include",
			};
			if (token) {
				fetchOptions.headers.Authorization = `Bearer ${token}`;
			}
			const response = await fetchWithSessionRefresh(
				"/api/v1/auth/profile",
				fetchOptions,
			);

			const data = await response.json();

			if (response.ok) {
				// Validate that we received user data with expected fields
				if (!data.user?.id) {
					console.error("Invalid user data in response:", data);
					return {
						success: false,
						error: "Invalid response from server",
					};
				}

				// Update both state and localStorage atomically
				setUser({
					...data.user,
					accepted_release_notes_versions:
						data.user.accepted_release_notes_versions || [],
				});
				localStorage.setItem(
					"user",
					JSON.stringify({
						...data.user,
						accepted_release_notes_versions:
							data.user.accepted_release_notes_versions || [],
					}),
				);

				return { success: true, user: data.user };
			} else {
				// Handle HTTP error responses (like 500 CORS errors)
				devLog("HTTP error response:", response.status, data);

				// Check if this is a CORS error based on the response data
				if (
					data.message?.includes("Not allowed by CORS") ||
					data.message?.includes("CORS") ||
					data.error?.includes("CORS")
				) {
					return {
						success: false,
						error:
							"CORS_ORIGIN mismatch - please set your URL in your environment variable",
					};
				}

				return {
					success: false,
					error: data.error || "Update failed",
					status: response.status,
				};
			}
		} catch (error) {
			// Check for CORS/network errors first
			if (isCorsError(error)) {
				return {
					success: false,
					error:
						"CORS_ORIGIN mismatch - please set your URL in your environment variable",
				};
			}

			// Check for other network errors
			if (
				error.name === "TypeError" &&
				error.message?.includes("Failed to fetch")
			) {
				return {
					success: false,
					error:
						"CORS_ORIGIN mismatch - please set your URL in your environment variable",
				};
			}

			return { success: false, error: "Network error occurred" };
		}
	};

	const setBackupPasswordReminder = useCallback((shown) => {
		setUser((prev) =>
			prev ? { ...prev, show_backup_password_reminder: shown } : prev,
		);
	}, []);

	const changePassword = async (currentPassword, newPassword, tfaToken) => {
		try {
			const fetchOptions = {
				method: "PUT",
				headers: {
					"Content-Type": "application/json",
				},
				body: JSON.stringify(
					tfaToken
						? { currentPassword, newPassword, token: tfaToken }
						: { currentPassword, newPassword },
				),
				credentials: "include",
			};
			if (token) {
				fetchOptions.headers.Authorization = `Bearer ${token}`;
			}
			const response = await fetchWithSessionRefresh(
				"/api/v1/auth/change-password",
				fetchOptions,
			);

			const data = await response.json();

			if (response.ok) {
				setBackupPasswordReminder(false);
				return { success: true };
			} else {
				// Handle HTTP error responses (like 500 CORS errors)
				devLog("HTTP error response:", response.status, data);

				// Check if this is a CORS error based on the response data
				if (
					data.message?.includes("Not allowed by CORS") ||
					data.message?.includes("CORS") ||
					data.error?.includes("CORS")
				) {
					return {
						success: false,
						error:
							"CORS_ORIGIN mismatch - please set your URL in your environment variable",
					};
				}

				return {
					success: false,
					error: data.error || "Password change failed",
					code: data.code,
				};
			}
		} catch (error) {
			// Check for CORS/network errors first
			if (isCorsError(error)) {
				return {
					success: false,
					error:
						"CORS_ORIGIN mismatch - please set your URL in your environment variable",
				};
			}

			// Check for other network errors
			if (
				error.name === "TypeError" &&
				error.message?.includes("Failed to fetch")
			) {
				return {
					success: false,
					error:
						"CORS_ORIGIN mismatch - please set your URL in your environment variable",
				};
			}

			return { success: false, error: "Network error occurred" };
		}
	};

	const acceptReleaseNotes = async (version) => {
		try {
			const headers = {
				"Content-Type": "application/json",
			};
			// Only add Authorization header if token exists (not OIDC)
			if (token) {
				headers.Authorization = `Bearer ${token}`;
			}
			const response = await fetchWithSessionRefresh(
				"/api/v1/release-notes-acceptance/accept",
				{
					method: "POST",
					headers,
					credentials: "include", // Include cookies for OIDC users
					body: JSON.stringify({ version }),
				},
			);

			const data = await response.json();

			if (response.ok) {
				// Update user state immediately with new accepted version
				const updatedAcceptedVersions = [
					...(user?.accepted_release_notes_versions || []),
					version,
				];

				const updatedUser = {
					...user,
					accepted_release_notes_versions: updatedAcceptedVersions,
				};

				// Update both state and localStorage atomically
				setUser(updatedUser);
				localStorage.setItem("user", JSON.stringify(updatedUser));

				return { success: true };
			} else {
				return {
					success: false,
					error: data.error || "Failed to accept release notes",
				};
			}
		} catch (error) {
			console.error("Error accepting release notes:", error);
			return { success: false, error: "Network error occurred" };
		}
	};

	// Permission checking functions
	const hasPermission = (permission) => {
		// If permissions are still loading, return false to show loading state
		if (permissionsLoading) {
			return false;
		}
		return permissions?.[permission] === true;
	};

	const canViewDashboard = () => hasPermission("can_view_dashboard");
	const canViewHosts = () => hasPermission("can_view_hosts");
	const canManageHosts = () => hasPermission("can_manage_hosts");
	const canViewPackages = () => hasPermission("can_view_packages");
	const canManagePackages = () => hasPermission("can_manage_packages");
	const canViewUsers = () => hasPermission("can_view_users");
	const canManageUsers = () => hasPermission("can_manage_users");
	const canViewReports = () => hasPermission("can_view_reports");
	const canExportData = () => hasPermission("can_export_data");
	const canManageSettings = () => hasPermission("can_manage_settings");
	const canManageNotifications = () =>
		hasPermission("can_manage_notifications");
	const canViewNotificationLogs = () =>
		hasPermission("can_view_notification_logs");
	// Client users patch and reboot from their own pages only: ee/msp/client/clientActions.js.
	const canManagePatching = () =>
		!clientUser && hasPermission("can_manage_patching");
	const canRebootHosts = () => !clientUser && hasPermission("can_reboot_hosts");
	const canManagePolicies = () => hasPermission("can_manage_policies");
	const canManageApprovalRules = () =>
		hasPermission("can_manage_approval_rules");
	const canViewCalendar = () => hasPermission("can_view_calendar");
	const canSubscribeCalendar = () =>
		canViewCalendar() && hasPermission("can_subscribe_calendar");
	const canManageCompliance = () => hasPermission("can_manage_compliance");
	const canManageDocker = () => hasPermission("can_manage_docker");
	const canManageAlerts = () => hasPermission("can_manage_alerts");
	const canManageAutomation = () => hasPermission("can_manage_automation");
	const canUseRemoteAccess = () => hasPermission("can_use_remote_access");
	const canManageLicense = () => hasPermission("can_manage_license");

	const { data: entitlements } = useQuery({
		...licenseEntitlementsQuery,
		enabled: !!user && !clientUser && isAuthPhase.ready(authPhase),
	});
	const { data: clientContext } = useQuery({
		...mspMeQuery(userId),
		enabled: clientUser && isAuthPhase.ready(authPhase),
	});

	const hasModule = (moduleKey) => {
		if (!moduleKey) return true;
		if (clientUser) return clientContext?.modules?.[moduleKey] === true;
		if (entitlements?.modules) {
			return moduleStatePresent(entitlements.modules[moduleKey]);
		}
		const modules = tenant?.modules;
		if (!modules) return true; // safety: empty/unknown -> treat as allowed
		if (modules === "*") return true;
		return modules
			.split(",")
			.map((m) => m.trim())
			.includes(moduleKey);
	};

	const SETUP_COMPLETE_CACHE_KEY = "patchmon_setup_complete";

	const clearStaleInstallState = useCallback(() => {
		setToken(null);
		setUser(null);
		setPermissions(null);
		setTenant({ modules: "*", host: "", slug: "", multi_context: false });
		queryClient.clear();
		for (const key of ["token", "user", SETUP_COMPLETE_CACHE_KEY]) {
			localStorage.removeItem(key);
		}
	}, [queryClient]);

	// Check if any admin users exist (for first-time setup)
	const checkAdminUsersExist = useCallback(async () => {
		setSetupCheckError(null);

		const cachedComplete =
			localStorage.getItem(SETUP_COMPLETE_CACHE_KEY) === "1";
		const trustCache = () => {
			if (!cachedComplete) return false;
			setSetupCheckError(null);
			setNeedsFirstTimeSetup(false);
			setAuthPhase(AUTH_PHASES.READY);
			return true;
		};

		try {
			const response = await fetch("/api/v1/settings/login-settings", {
				method: "GET",
				headers: {
					"Content-Type": "application/json",
				},
			});

			if (response.ok) {
				const data = await response.json();

				// If OIDC is enabled with auto-create users, bypass the welcome page
				// The first user will be created via OIDC JIT provisioning as admin
				if (!data.hasAdminUsers && data.oidc?.canBypassWelcome) {
					devLog(
						"No admin users, but OIDC can handle first user - bypassing welcome page",
					);
					setNeedsFirstTimeSetup(false);
				} else if (!data.hasAdminUsers && data.portal?.canBypassWelcome) {
					setNeedsFirstTimeSetup(false);
				} else {
					setNeedsFirstTimeSetup(!data.hasAdminUsers);
					if (data.hasAdminUsers) {
						localStorage.setItem(SETUP_COMPLETE_CACHE_KEY, "1");
					}
				}
				if (!data.hasAdminUsers) {
					clearStaleInstallState();
				}

				setSetupCheckError(null);
				setAuthPhase(AUTH_PHASES.READY); // Setup check complete, move to ready phase
			} else if (trustCache()) {
				return;
			} else if (response.status === 429) {
				// Rate limited - do not show first-time setup
				setSetupCheckError("rate_limited");
				setNeedsFirstTimeSetup(false);
				setAuthPhase(AUTH_PHASES.READY);
			} else if (response.status === 403) {
				// Check for CORS_ORIGIN mismatch (access from wrong URL)
				try {
					const data = await response.json();
					if (
						data?.code === "cors_mismatch" ||
						data?.error?.includes("CORS_ORIGIN")
					) {
						setSetupCheckError("cors_mismatch");
					} else {
						setSetupCheckError("server_unavailable");
					}
				} catch {
					setSetupCheckError("server_unavailable");
				}
				setNeedsFirstTimeSetup(false);
				setAuthPhase(AUTH_PHASES.READY);
			} else if (response.status === 502 || response.status === 503) {
				// 502/503 from nginx: backend unreachable. Could be backend down,
				// or nginx converting 403 to 502 (proxy_next_upstream). Show message
				// that mentions CORS so user checks CORS_ORIGIN when using wrong URL.
				setSetupCheckError("server_or_cors");
				setNeedsFirstTimeSetup(false);
				setAuthPhase(AUTH_PHASES.READY);
			} else {
				// 5xx, 4xx (e.g. 500 DB error) - backend/DB not accessible
				setSetupCheckError("server_unavailable");
				setNeedsFirstTimeSetup(false);
				setAuthPhase(AUTH_PHASES.READY);
			}
		} catch (error) {
			console.error("Error checking admin users:", error);
			if (trustCache()) return;
			// Network error or backend unreachable - could be CORS when behind proxy
			setSetupCheckError("server_or_cors");
			setNeedsFirstTimeSetup(false);
			setAuthPhase(AUTH_PHASES.READY);
		}
	}, [clearStaleInstallState]);

	// Check for admin users ONLY when in CHECKING_SETUP phase
	useEffect(() => {
		if (isAuthPhase.checkingSetup(authPhase)) {
			checkAdminUsersExist();
		}
	}, [authPhase, checkAdminUsersExist]);

	const retrySetupCheck = useCallback(() => {
		setSetupCheckError(null);
		setAuthPhase(AUTH_PHASES.CHECKING_SETUP);
	}, []);

	const setAuthState = (authToken, authUser, options = {}) => {
		const { keepWizardVisible = false } = options;
		claimCache(authUser);

		// Use flushSync to ensure all state updates are applied synchronously
		flushSync(() => {
			setToken(authToken);
			setUser({
				...authUser,
				accepted_release_notes_versions:
					authUser.accepted_release_notes_versions || [],
			});
			if (!keepWizardVisible) {
				setNeedsFirstTimeSetup(false);
				setFirstTimeWizardActive(false);
			} else {
				setFirstTimeWizardActive(true);
			}
			setAuthPhase(
				needsAccountSetup(authUser)
					? AUTH_PHASES.ACCOUNT_SETUP_REQUIRED
					: AUTH_PHASES.READY,
			);
		});

		if (!keepWizardVisible) {
			// Cache setup complete (user just created admin account or logged in)
			localStorage.setItem(SETUP_COMPLETE_CACHE_KEY, "1");
		}

		// Store user in localStorage (for session recovery)
		localStorage.setItem(
			"user",
			JSON.stringify({
				...authUser,
				accepted_release_notes_versions:
					authUser.accepted_release_notes_versions || [],
			}),
		);

		// Token is NOT stored in localStorage to prevent XSS attacks
		// All auth now uses httpOnly cookies set by the server
		// Remove any stale token from localStorage
		localStorage.removeItem("token");

		if (needsAccountSetup(authUser)) return;
		// Fetch permissions and multi-context - works with cookies if token is null
		fetchPermissions(authToken);
		fetchTenantContext(authToken);
	};

	const completeFirstTimeWizard = () => {
		setFirstTimeWizardActive(false);
		setNeedsFirstTimeSetup(false);
		localStorage.setItem(SETUP_COMPLETE_CACHE_KEY, "1");
	};

	// Computed loading state based on phase and permissions state
	const isLoading = !isAuthPhase.ready(authPhase) || permissionsLoading;

	// Function to check authentication status
	// With httpOnly cookie auth, we check for user presence (server validates via cookies)
	const isAuthenticated = () => {
		// User presence indicates valid session (token is in httpOnly cookie)
		return !!(user && isAuthPhase.ready(authPhase));
	};

	const value = {
		user,
		token,
		permissions,
		isLoading,
		needsFirstTimeSetup,
		firstTimeWizardActive,
		setupCheckError,
		retrySetupCheck,
		authPhase,
		login,
		logout,
		updateProfile,
		changePassword,
		setBackupPasswordReminder,
		refreshPermissions,
		refetchUser,
		userChanged,
		setAuthState,
		completeFirstTimeWizard,
		refreshAccountSetup,
		isAuthenticated,
		hasPermission,
		canViewDashboard,
		canViewHosts,
		canManageHosts,
		canViewPackages,
		canManagePackages,
		canViewUsers,
		canManageUsers,
		canViewReports,
		canExportData,
		canManageSettings,
		canManageNotifications,
		canViewNotificationLogs,
		canManagePatching,
		canRebootHosts,
		canManagePolicies,
		canManageApprovalRules,
		canViewCalendar,
		canSubscribeCalendar,
		canManageCompliance,
		canManageDocker,
		canManageAlerts,
		canManageAutomation,
		canUseRemoteAccess,
		canManageLicense,
		acceptReleaseNotes,
		// Multi-context module feature flags
		tenant,
		entitlements,
		hasModule,
		refetchTenantContext: fetchTenantContext,
	};

	return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
};
