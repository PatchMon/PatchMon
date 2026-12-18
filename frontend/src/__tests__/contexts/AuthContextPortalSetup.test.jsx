import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, waitFor as rtlWaitFor, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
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
		</div>
	);
};

const renderProvider = () =>
	render(
		<QueryClientProvider client={new QueryClient()}>
			<AuthProvider>
				<Probe />
			</AuthProvider>
		</QueryClientProvider>,
	);

const stubFetch = (loginSettings) => {
	vi.stubGlobal(
		"fetch",
		vi.fn((url) =>
			url === "/api/v1/settings/login-settings"
				? json(200, loginSettings)
				: json(404, {}),
		),
	);
};

describe("first-run setup on an instance set up through the client portal", () => {
	afterEach(() => {
		localStorage.clear();
		vi.restoreAllMocks();
		vi.unstubAllGlobals();
		window.history.replaceState(null, "", "/");
	});

	const start = () => {
		localStorage.setItem.mockClear();
		window.history.replaceState(null, "", "/login");
		renderProvider();
	};

	const settle = () =>
		waitFor(() =>
			expect(screen.getByTestId("phase")).toHaveTextContent(AUTH_PHASES.READY),
		);

	it("skips the setup wizard when the client portal sets the instance up", async () => {
		stubFetch({
			hasAdminUsers: false,
			oidc: { canBypassWelcome: false },
			portal: { canBypassWelcome: true },
		});
		start();
		await settle();
		expect(screen.getByTestId("setup")).toHaveTextContent("false");
		expect(localStorage.setItem).not.toHaveBeenCalledWith(
			"patchmon_setup_complete",
			"1",
		);
	});

	it.each([
		["says no", { canBypassWelcome: false }],
		["is absent", undefined],
	])("keeps the setup wizard when the portal flag %s", async (_l, portal) => {
		stubFetch({
			hasAdminUsers: false,
			oidc: { canBypassWelcome: false },
			portal,
		});
		start();
		await settle();
		expect(screen.getByTestId("setup")).toHaveTextContent("true");
	});

	it("ignores the portal flag once an administrator exists", async () => {
		stubFetch({
			hasAdminUsers: true,
			oidc: { canBypassWelcome: false },
			portal: { canBypassWelcome: true },
		});
		start();
		await settle();
		expect(screen.getByTestId("setup")).toHaveTextContent("false");
		expect(localStorage.setItem).toHaveBeenCalledWith(
			"patchmon_setup_complete",
			"1",
		);
	});
});

describe("return from a client portal sign-in", () => {
	afterEach(() => {
		localStorage.clear();
		vi.restoreAllMocks();
		vi.unstubAllGlobals();
		window.history.replaceState(null, "", "/");
	});

	it("drops the portal=success marker from the address bar and checks the session", async () => {
		window.history.replaceState(null, "", "/?portal=success");
		vi.stubGlobal(
			"fetch",
			vi.fn((url) =>
				url === "/api/v1/auth/profile"
					? json(200, { user: { id: "u1", username: "owner", role: "admin" } })
					: json(200, {}),
			),
		);
		renderProvider();
		expect(window.location.search).toBe("");
		await waitFor(() =>
			expect(screen.getByTestId("phase")).toHaveTextContent(AUTH_PHASES.READY),
		);
		expect(global.fetch).toHaveBeenCalledWith(
			"/api/v1/auth/profile",
			expect.anything(),
		);
	});
});
