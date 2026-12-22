import {
	act,
	fireEvent,
	render,
	screen,
	waitFor,
} from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import Login from "../../pages/Login";

const mocks = vi.hoisted(() => ({
	verifyTfa: vi.fn(),
	setAuthState: vi.fn(),
	login: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ login: mocks.login, setAuthState: mocks.setAuthState }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false, isDark: false }),
	useForcedDark: () => {},
}));
vi.mock("../../components/glass/useMotionAllowed", () => ({
	useMotionAllowed: () => false,
}));
vi.mock("../../utils/routePrefetch", () => ({ prefetchRoute: vi.fn() }));
vi.mock("../../utils/api", () => ({
	authAPI: { verifyTfa: mocks.verifyTfa, signup: vi.fn() },
	getGlobalTimezone: vi.fn(() => "UTC"),
	isCorsError: vi.fn(() => false),
}));

const BUTTON = "Continue with your PatchMon account";

const json = (body) => Promise.resolve({ ok: true, json: () => body });

const stubFetch = ({ portal, oidc, loginSettings }) =>
	vi.stubGlobal(
		"fetch",
		vi.fn((url) => {
			if (url === "/api/v1/auth/portal/config") return portal;
			if (url === "/api/v1/settings/login-settings" && loginSettings) {
				return json(loginSettings);
			}
			if (url === "/api/v1/auth/oidc/config") {
				return json(
					oidc ?? {
						enabled: false,
						disableLocalAuth: false,
						passwordFallback: false,
					},
				);
			}
			return Promise.resolve({ ok: false, status: 404, json: () => ({}) });
		}),
	);

const renderLogin = (entry = "/login") =>
	render(
		<MemoryRouter initialEntries={[entry]}>
			<Login />
		</MemoryRouter>,
	);

const originalLocation = window.location;

const StateProbe = () => {
	const location = useLocation();
	return (
		<>
			<div data-testid="history-state">
				{JSON.stringify(location.state ?? null)}
			</div>
			<div data-testid="path">{`${location.pathname}${location.search}`}</div>
		</>
	);
};

describe("Login: Continue with your PatchMon account", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		Object.defineProperty(window, "location", {
			configurable: true,
			value: originalLocation,
		});
	});

	it("shows the button beside the password form when the server offers it", async () => {
		stubFetch({ portal: json({ enabled: true }) });
		renderLogin();
		expect(
			await screen.findByRole("button", { name: BUTTON }),
		).toBeInTheDocument();
		expect(screen.getByLabelText("Password")).toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Login with SSO" }),
		).not.toBeInTheDocument();
	});

	it("signs in with an email address and password without opening the client portal", async () => {
		stubFetch({ portal: json({ enabled: true }) });
		mocks.login.mockResolvedValue({ success: true });
		renderLogin();
		fireEvent.change(await screen.findByLabelText("Username or Email"), {
			target: { name: "username", value: "owner@corp.test" },
		});
		fireEvent.change(screen.getByLabelText("Password"), {
			target: { name: "password", value: "Backup-Pass-9!" },
		});
		fireEvent.submit(screen.getByLabelText("Password").closest("form"));
		await waitFor(() =>
			expect(mocks.login).toHaveBeenCalledWith(
				"owner@corp.test",
				"Backup-Pass-9!",
			),
		);
		expect(fetch.mock.calls.map(([url]) => url)).not.toContain(
			"/api/v1/auth/portal/login",
		);
	});

	it("shows it next to the SSO button when both are configured", async () => {
		stubFetch({
			portal: json({ enabled: true }),
			oidc: {
				enabled: true,
				buttonText: "Login with SSO",
				disableLocalAuth: false,
				passwordFallback: false,
			},
		});
		renderLogin();
		expect(
			await screen.findByRole("button", { name: BUTTON }),
		).toBeInTheDocument();
		expect(
			screen.getByRole("button", { name: "Login with SSO" }),
		).toBeInTheDocument();
	});

	it.each([
		["the server turns it off", () => json({ enabled: false })],
		[
			"the server has no such endpoint",
			() => Promise.resolve({ ok: false, status: 404, json: () => ({}) }),
		],
		[
			"the request fails",
			() => Promise.reject(new TypeError("Failed to fetch")),
		],
	])("hides the button when %s", async (_label, portal) => {
		stubFetch({ portal: portal() });
		renderLogin();
		expect(await screen.findByLabelText("Password")).toBeInTheDocument();
		await act(async () => {});
		expect(
			screen.queryByRole("button", { name: BUTTON }),
		).not.toBeInTheDocument();
	});

	it("starts the hand-off with a full navigation to the server", async () => {
		stubFetch({ portal: json({ enabled: true }) });
		const location = { ...originalLocation, href: "http://localhost/login" };
		Object.defineProperty(window, "location", {
			configurable: true,
			value: location,
		});
		sessionStorage.setItem("explicit_logout", "true");
		renderLogin();
		fireEvent.click(await screen.findByRole("button", { name: BUTTON }));
		expect(location.href).toBe("/api/v1/auth/portal/login");
		expect(sessionStorage.getItem("explicit_logout")).toBeNull();
	});

	describe("Open PatchMon from the client portal (/login?portal=1)", () => {
		const at = (search) => {
			const location = {
				...originalLocation,
				pathname: "/login",
				search,
				href: `http://localhost/login${search}`,
			};
			Object.defineProperty(window, "location", {
				configurable: true,
				value: location,
			});
			return location;
		};
		let replace;
		beforeEach(() => {
			sessionStorage.clear();
			replace = vi
				.spyOn(window.history, "replaceState")
				.mockImplementation(() => {});
		});
		afterEach(() => replace.mockRestore());

		it("starts the hand-off once, and removes the marker from the address", async () => {
			stubFetch({ portal: json({ enabled: true }) });
			const location = at("?portal=1");
			sessionStorage.setItem("explicit_logout", "true");
			renderLogin();
			await vi.waitFor(() =>
				expect(location.href).toBe("/api/v1/auth/portal/login"),
			);
			expect(replace.mock.calls.map((c) => c[2])).toContain("/login");
			expect(sessionStorage.getItem("explicit_logout")).toBeNull();
		});

		it("shows the normal page when the hand-off was already started moments ago", async () => {
			stubFetch({ portal: json({ enabled: true }) });
			sessionStorage.setItem("portal_auto_started_at", String(Date.now()));
			const location = at("?portal=1");
			renderLogin();
			expect(
				await screen.findByRole("button", { name: BUTTON }),
			).toBeInTheDocument();
			expect(location.href).toBe("http://localhost/login?portal=1");
		});

		it("does nothing automatic when the server does not offer the hand-off", async () => {
			stubFetch({ portal: json({ enabled: false }) });
			const location = at("?portal=1");
			renderLogin();
			expect(await screen.findByLabelText("Password")).toBeInTheDocument();
			await act(async () => {});
			expect(location.href).toBe("http://localhost/login?portal=1");
			expect(replace.mock.calls.map((c) => c[2])).toContain("/login");
		});

		it.each(["?portal=true", "?portal=0", "?portal=1&error=boom"])(
			"does nothing automatic for %s",
			async (search) => {
				stubFetch({ portal: json({ enabled: true }) });
				const location = at(search);
				renderLogin();
				expect(
					await screen.findByRole("button", { name: BUTTON }),
				).toBeInTheDocument();
				await act(async () => {});
				expect(location.href).toBe(`http://localhost/login${search}`);
			},
		);
	});

	it("opens on the two-factor step when the hand-off asks for it", async () => {
		stubFetch({ portal: json({ enabled: true }) });
		mocks.verifyTfa.mockResolvedValue({
			data: { token: "t", user: { id: "u1" } },
		});
		render(
			<MemoryRouter
				initialEntries={[
					{
						pathname: "/login",
						state: { portalTfa: { username: "owner", tfaTicket: "ticket-1" } },
					},
				]}
			>
				<Login />
				<StateProbe />
			</MemoryRouter>,
		);
		const code = await screen.findByLabelText("Verification Code");
		expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
		expect(screen.getByTestId("history-state")).toHaveTextContent("null");
		fireEvent.change(code, { target: { name: "token", value: "123456" } });
		await act(async () => {
			fireEvent.click(screen.getByRole("button", { name: "Verify Code" }));
		});
		expect(mocks.verifyTfa).toHaveBeenCalledWith(
			"owner",
			"123456",
			false,
			"ticket-1",
		);
		expect(mocks.setAuthState).toHaveBeenCalledWith("t", { id: "u1" });
		expect(screen.getByTestId("path")).toHaveTextContent(/^\/$/);
	});

	it("returns to My Profile after a fresh sign-in asked for by Set a Password", async () => {
		stubFetch({ portal: json({ enabled: true }) });
		sessionStorage.setItem("portal_reauth_at", String(Date.now()));
		mocks.verifyTfa.mockResolvedValue({
			data: { token: "t", user: { id: "u1" } },
		});
		render(
			<MemoryRouter
				initialEntries={[
					{
						pathname: "/login",
						state: { portalTfa: { username: "owner", tfaTicket: "ticket-1" } },
					},
				]}
			>
				<Login />
				<StateProbe />
			</MemoryRouter>,
		);
		fireEvent.change(await screen.findByLabelText("Verification Code"), {
			target: { name: "token", value: "123456" },
		});
		await act(async () => {
			fireEvent.click(screen.getByRole("button", { name: "Verify Code" }));
		});
		expect(screen.getByTestId("path")).toHaveTextContent(
			"/settings/profile?tab=password",
		);
		expect(sessionStorage.getItem("portal_reauth_at")).toBeNull();
	});

	const HINT =
		/This PatchMon instance is new\. The person who signed up for it sets it up by signing in with their PatchMon account\./;

	const expectSetupOnly = async () => {
		expect(await screen.findByText(HINT)).toBeInTheDocument();
		expect(screen.getByRole("button", { name: BUTTON })).toBeInTheDocument();
		await act(async () => {});
		expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
		expect(
			screen.queryByLabelText("Username or Email"),
		).not.toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Sign in" }),
		).not.toBeInTheDocument();
		expect(screen.queryByText("or")).not.toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: /Login with Discord/ }),
		).not.toBeInTheDocument();
		expect(
			screen.queryByRole("button", { name: "Login with SSO" }),
		).not.toBeInTheDocument();
	};

	it("offers only the button on a new instance set up through the client portal", async () => {
		stubFetch({
			portal: json({ enabled: true, setupViaPortal: true }),
			loginSettings: {
				signup_enabled: true,
				show_github_version_on_login: false,
				discord: { enabled: true, buttonText: "Login with Discord" },
			},
			oidc: {
				enabled: true,
				buttonText: "Login with SSO",
				disableLocalAuth: false,
				passwordFallback: false,
			},
		});
		renderLogin();
		await expectSetupOnly();
	});

	it("keeps the Discord button on an instance that is already set up", async () => {
		stubFetch({
			portal: json({ enabled: true }),
			loginSettings: {
				show_github_version_on_login: false,
				discord: { enabled: true, buttonText: "Login with Discord" },
			},
		});
		renderLogin();
		expect(
			await screen.findByRole("button", { name: /Login with Discord/ }),
		).toBeInTheDocument();
	});

	it("also takes the first-run signal from the login settings", async () => {
		stubFetch({
			portal: json({ enabled: true }),
			loginSettings: {
				show_github_version_on_login: false,
				portal: { canBypassWelcome: true },
			},
		});
		renderLogin();
		await expectSetupOnly();
	});

	it("keeps the password form hidden until the portal check answers", async () => {
		let answer;
		stubFetch({
			portal: new Promise((resolve) => {
				answer = resolve;
			}),
		});
		renderLogin();
		await act(async () => {});
		expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
		await act(async () => {
			answer({ ok: true, json: () => ({ enabled: false }) });
		});
		expect(await screen.findByLabelText("Password")).toBeInTheDocument();
		expect(screen.queryByText(HINT)).not.toBeInTheDocument();
	});
});
