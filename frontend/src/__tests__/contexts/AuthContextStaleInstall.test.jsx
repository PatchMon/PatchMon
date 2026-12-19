import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, waitFor as rtlWaitFor, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AUTH_PHASES } from "../../constants/authPhases";
import { AuthProvider, useAuth } from "../../contexts/AuthContext";

vi.mock("../../queries/pageQueries", () => ({
	licenseEntitlementsQuery: {
		queryKey: ["license", "entitlements"],
		queryFn: () => Promise.resolve({ state: "unlicensed", modules: {} }),
	},
}));

const waitFor = (assertion) => rtlWaitFor(assertion, { timeout: 5000 });

const json = (status, body) =>
	Promise.resolve({
		ok: status < 400,
		status,
		json: () => Promise.resolve(body),
	});

const Probe = () => {
	const auth = useAuth();
	return (
		<div>
			<span data-testid="phase">{auth.authPhase}</span>
			<span data-testid="setup">{String(auth.needsFirstTimeSetup)}</span>
			<span data-testid="user">{auth.user?.username ?? "none"}</span>
			<span data-testid="error">{String(auth.setupCheckError)}</span>
		</div>
	);
};

const staleUser = { id: "u1", username: "old-admin", role: "admin" };

let store;
let queryClient;

const start = (path, fetchImpl) => {
	vi.stubGlobal("fetch", vi.fn(fetchImpl));
	window.history.replaceState(null, "", path);
	queryClient = new QueryClient();
	queryClient.setQueryData(["hosts"], [{ id: "h1" }]);
	render(
		<QueryClientProvider client={queryClient}>
			<AuthProvider>
				<Probe />
			</AuthProvider>
		</QueryClientProvider>,
	);
};

const settle = () =>
	waitFor(() =>
		expect(screen.getByTestId("phase")).toHaveTextContent(AUTH_PHASES.READY),
	);

const loginSettings =
	(body, profile = json(404, {})) =>
	(url) => {
		if (url === "/api/v1/settings/login-settings") return json(200, body);
		if (url === "/api/v1/auth/profile") return profile;
		return json(404, {});
	};

describe("a browser left over from a previous install", () => {
	beforeEach(() => {
		store = new Map([
			["patchmon_setup_complete", "1"],
			["user", JSON.stringify(staleUser)],
			["token", "old-token"],
		]);
		localStorage.getItem.mockImplementation((k) =>
			store.has(k) ? store.get(k) : null,
		);
		localStorage.setItem.mockImplementation((k, v) => store.set(k, String(v)));
		localStorage.removeItem.mockImplementation((k) => store.delete(k));
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		localStorage.getItem.mockReset();
		localStorage.setItem.mockReset();
		localStorage.removeItem.mockReset();
		window.history.replaceState(null, "", "/");
	});

	it.each([["/login"], ["/"]])(
		"goes to setup and clears stored auth on %s when the server has no users",
		async (path) => {
			start(
				path,
				loginSettings({
					hasAdminUsers: false,
					oidc: { canBypassWelcome: false },
				}),
			);
			await settle();
			expect(screen.getByTestId("setup")).toHaveTextContent("true");
			expect(screen.getByTestId("user")).toHaveTextContent("none");
			expect(store.has("user")).toBe(false);
			expect(store.has("token")).toBe(false);
			expect(store.has("patchmon_setup_complete")).toBe(false);
			expect(queryClient.getQueryData(["hosts"])).toBeUndefined();
		},
	);

	it("keeps a normal install with users on the login page", async () => {
		start(
			"/login",
			loginSettings({ hasAdminUsers: true, oidc: { canBypassWelcome: false } }),
		);
		await settle();
		expect(screen.getByTestId("setup")).toHaveTextContent("false");
		expect(store.get("patchmon_setup_complete")).toBe("1");
		expect(queryClient.getQueryData(["hosts"])).toEqual([{ id: "h1" }]);
	});

	it("keeps a valid session without asking for setup", async () => {
		start(
			"/",
			loginSettings({ hasAdminUsers: false }, json(200, { user: staleUser })),
		);
		await settle();
		expect(screen.getByTestId("user")).toHaveTextContent("old-admin");
		expect(screen.getByTestId("setup")).toHaveTextContent("false");
	});

	it("trusts the cached setup flag when the check cannot reach the server", async () => {
		start("/login", (url) =>
			url === "/api/v1/settings/login-settings" ? json(429, {}) : json(404, {}),
		);
		await settle();
		expect(screen.getByTestId("setup")).toHaveTextContent("false");
		expect(screen.getByTestId("error")).toHaveTextContent("null");
		expect(store.get("patchmon_setup_complete")).toBe("1");
	});
});
