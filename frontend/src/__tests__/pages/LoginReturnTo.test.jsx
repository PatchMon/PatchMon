import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import Login from "../../pages/Login";

const mocks = vi.hoisted(() => ({
	login: vi.fn(),
	setAuthState: vi.fn(),
	navigate: vi.fn(),
	verifyTfa: vi.fn(),
	leave: vi.fn(),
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
vi.mock("../../utils/returnTo", async () => {
	const actual = await vi.importActual("../../utils/returnTo");
	return { ...actual, leaveForReturnTo: mocks.leave };
});
vi.mock("react-router-dom", async () => {
	const actual = await vi.importActual("react-router-dom");
	return { ...actual, useNavigate: () => mocks.navigate };
});

const CONSENT = "/oauth/authorize?client_id=abc&state=xyz";

const renderAt = (returnTo) =>
	render(
		<MemoryRouter
			initialEntries={[`/login?return_to=${encodeURIComponent(returnTo)}`]}
		>
			<Login />
		</MemoryRouter>,
	);

const signIn = async () => {
	await act(async () => {});
	fireEvent.change(screen.getByLabelText("Username or Email"), {
		target: { name: "username", value: "admin" },
	});
	fireEvent.change(screen.getByLabelText("Password"), {
		target: { name: "password", value: "secret" },
	});
	await act(async () => {
		fireEvent.submit(
			screen.getByRole("button", { name: "Sign in" }).closest("form"),
		);
	});
};

describe("Login return_to hand-off", () => {
	beforeEach(() => {
		vi.stubGlobal(
			"fetch",
			vi.fn(() => Promise.resolve({ ok: false, json: () => ({}) })),
		);
		for (const fn of Object.values(mocks)) fn.mockReset();
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it("returns to the consent page after a password sign-in", async () => {
		mocks.login.mockResolvedValue({ success: true });
		renderAt(CONSENT);
		await signIn();
		expect(mocks.leave).toHaveBeenCalledWith(CONSENT);
		expect(mocks.navigate).not.toHaveBeenCalled();
	});

	it("returns to the consent page after two-factor verification", async () => {
		mocks.login.mockResolvedValue({ requiresTfa: true, tfaTicket: "t" });
		mocks.verifyTfa.mockResolvedValue({ data: { token: "jwt", user: {} } });
		renderAt(CONSENT);
		await signIn();
		expect(mocks.leave).not.toHaveBeenCalled();

		fireEvent.change(screen.getByLabelText("Verification Code"), {
			target: { name: "token", value: "123456" },
		});
		await act(async () => {
			fireEvent.submit(
				screen.getByRole("button", { name: "Verify Code" }).closest("form"),
			);
		});
		expect(mocks.leave).toHaveBeenCalledWith(CONSENT);
		expect(mocks.navigate).not.toHaveBeenCalled();
	});

	it.each([
		"https://evil",
		"//evil",
		"/\\evil",
		"/settings",
		"javascript:alert(1)",
	])("ignores %j and goes to the dashboard", async (target) => {
		mocks.login.mockResolvedValue({ success: true });
		renderAt(target);
		await signIn();
		expect(mocks.leave).not.toHaveBeenCalled();
		expect(mocks.navigate).toHaveBeenCalledWith("/");
	});
});
