import { render, screen, waitFor } from "@testing-library/react";
import { StrictMode } from "react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import PortalSignIn from "../../pages/PortalSignIn";
import {
	markPortalReauth,
	takePortalReauth,
} from "../../utils/portalAssertion";
import { memoryStorage } from "../memoryStorage";

const mocks = vi.hoisted(() => ({
	callback: vi.fn(),
	take: vi.fn(),
	replace: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ user: null }),
}));
vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useForcedDark: () => {},
}));
vi.mock("../../utils/api", () => ({
	portalAPI: { callback: mocks.callback },
}));
vi.mock("../../utils/portalAssertion", async () => {
	const actual = await vi.importActual("../../utils/portalAssertion");
	return { ...actual, takePortalAssertion: mocks.take };
});

const Probe = ({ name }) => {
	const location = useLocation();
	return <div data-testid={name}>{JSON.stringify(location.state ?? null)}</div>;
};

const renderPage = () =>
	render(
		<StrictMode>
			<MemoryRouter initialEntries={["/login/portal"]}>
				<Routes>
					<Route path="/login/portal" element={<PortalSignIn />} />
					<Route path="/login" element={<Probe name="login" />} />
					<Route
						path="/login/connect-sso"
						element={<Probe name="connect-sso" />}
					/>
				</Routes>
			</MemoryRouter>
		</StrictMode>,
	);

const httpError = (status, error) =>
	Object.assign(new Error(String(status)), {
		response: { status, data: error ? { error } : {} },
	});

const originalLocation = window.location;

describe("PortalSignIn", () => {
	beforeEach(() => {
		vi.clearAllMocks();
		mocks.take.mockReturnValue("signed.jwt.value");
		sessionStorage.setItem("explicit_logout", "true");
		Object.defineProperty(window, "location", {
			configurable: true,
			value: { ...originalLocation, replace: mocks.replace },
		});
	});

	afterEach(() => {
		Object.defineProperty(window, "location", {
			configurable: true,
			value: originalLocation,
		});
		sessionStorage.clear();
	});

	it("posts the assertion and loads the app once the session starts", async () => {
		mocks.callback.mockResolvedValue({
			data: { redirect: "/?portal=success" },
		});
		renderPage();
		expect(screen.getByRole("status")).toHaveTextContent(
			"Checking your PatchMon account",
		);
		await waitFor(() =>
			expect(mocks.replace).toHaveBeenCalledWith("/?portal=success"),
		);
		expect(mocks.callback).toHaveBeenCalledTimes(1);
		expect(mocks.callback).toHaveBeenCalledWith("signed.jwt.value");
		expect(mocks.take).toHaveBeenCalledTimes(1);
		expect(sessionStorage.getItem("explicit_logout")).toBeNull();
	});

	it.each([
		["the session starts", { redirect: "/?portal=success" }],
		[
			"the authenticator code is asked for",
			{ requiresTfa: true, username: "owner", tfaTicket: "ticket-1" },
		],
	])(
		"keeps the way back to Set a Password in a new tab when %s",
		async (_name, data) => {
			vi.stubGlobal("localStorage", memoryStorage());
			markPortalReauth("u1");
			sessionStorage.clear();
			mocks.callback.mockResolvedValue({ data });
			renderPage();
			await waitFor(() =>
				data.requiresTfa
					? expect(screen.getByTestId("login")).toBeInTheDocument()
					: expect(mocks.replace).toHaveBeenCalledWith("/?portal=success"),
			);
			expect(takePortalReauth("u1")).toBe(true);
			vi.unstubAllGlobals();
		},
	);

	it.each(["//evil.example/", "/\t/evil.example/", "https://evil.example/"])(
		"never follows the redirect %j off the site",
		async (redirect) => {
			mocks.callback.mockResolvedValue({ data: { redirect } });
			renderPage();
			await waitFor(() => expect(mocks.replace).toHaveBeenCalledWith("/"));
		},
	);

	it("hands a two-factor account to the normal two-factor step", async () => {
		mocks.callback.mockResolvedValue({
			data: { requiresTfa: true, username: "owner", tfaTicket: "ticket-1" },
		});
		renderPage();
		const login = await screen.findByTestId("login");
		expect(JSON.parse(login.textContent)).toEqual({
			portalTfa: { username: "owner", tfaTicket: "ticket-1" },
		});
		expect(mocks.replace).not.toHaveBeenCalled();
	});

	it("sends a first sign-in to an account with its own password to the confirmation page", async () => {
		mocks.callback.mockResolvedValue({
			data: { redirect: "/login/connect-sso", confirmLink: true },
		});
		renderPage();
		const page = await screen.findByTestId("connect-sso");
		expect(JSON.parse(page.textContent)).toEqual({ via: "portal" });
		expect(mocks.replace).not.toHaveBeenCalled();
	});

	it.each([
		[400, "This sign-in has expired. Start again from the sign-in page."],
		[
			401,
			"Sign-in through the client portal failed. Start again from the sign-in page.",
		],
		[
			403,
			"Unable to sign in with this account. Ask an administrator of this PatchMon instance to add you.",
		],
	])("shows the server's refusal for a %i", async (status, message) => {
		mocks.callback.mockRejectedValue(httpError(status, message));
		renderPage();
		expect(await screen.findByRole("alert")).toHaveTextContent(message);
		expect(screen.getByRole("heading")).toHaveTextContent(
			"Sign-in did not complete",
		);
		expect(
			screen.getByRole("link", { name: "Back to sign in" }),
		).toHaveAttribute("href", "/login");
		expect(mocks.replace).not.toHaveBeenCalled();
	});

	it("explains a lockout", async () => {
		mocks.callback.mockRejectedValue(httpError(429));
		renderPage();
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"Too many sign-in attempts",
		);
	});

	it("explains a network failure", async () => {
		mocks.callback.mockRejectedValue(new TypeError("Network Error"));
		renderPage();
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"PatchMon could not be reached",
		);
	});

	it("does not call the server when the link carries no assertion", async () => {
		mocks.take.mockReturnValue(null);
		renderPage();
		expect(await screen.findByRole("alert")).toHaveTextContent(
			"This sign-in link is incomplete or has already been used",
		);
		expect(mocks.callback).not.toHaveBeenCalled();
	});
});
