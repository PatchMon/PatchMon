import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import Login from "../../pages/Login";

const mocks = vi.hoisted(() => ({
	verifyTfa: vi.fn(),
	setAuthState: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ login: vi.fn(), setAuthState: mocks.setAuthState }),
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

const stubFetch = ({ portal, oidc }) =>
	vi.stubGlobal(
		"fetch",
		vi.fn((url) => {
			if (url === "/api/v1/auth/portal/config") return portal;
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
		<div data-testid="history-state">
			{JSON.stringify(location.state ?? null)}
		</div>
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
	});
});
