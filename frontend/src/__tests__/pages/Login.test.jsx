import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import Login from "../../pages/Login";
import {
	clearShellEntrance,
	consumeShellEntrance,
	LOGIN_EXIT_MS,
} from "../../utils/loginTransition";

const mocks = vi.hoisted(() => ({
	login: vi.fn(),
	setAuthState: vi.fn(),
	navigate: vi.fn(),
	motionAllowed: { value: true },
	prefetchRoute: vi.fn(),
	verifyTfa: vi.fn(),
}));

vi.mock("../../contexts/AuthContext", () => ({
	useAuth: () => ({ login: mocks.login, setAuthState: mocks.setAuthState }),
}));

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false, isDark: false }),
	useForcedDark: () => {},
}));

vi.mock("../../components/glass/useMotionAllowed", () => ({
	useMotionAllowed: () => mocks.motionAllowed.value,
}));

vi.mock("../../utils/routePrefetch", () => ({
	prefetchRoute: mocks.prefetchRoute,
}));

vi.mock("../../utils/api", () => ({
	authAPI: { verifyTfa: mocks.verifyTfa, signup: vi.fn() },
	getGlobalTimezone: vi.fn(() => "UTC"),
	isCorsError: vi.fn(() => false),
}));

vi.mock("react-router-dom", async () => {
	const actual = await vi.importActual("react-router-dom");
	return { ...actual, useNavigate: () => mocks.navigate };
});

const renderLogin = () =>
	render(
		<MemoryRouter>
			<Login />
		</MemoryRouter>,
	);

const root = (container) => container.firstChild;

const fillAndSubmit = async () => {
	await act(async () => {});
	fireEvent.change(screen.getByLabelText("Username or Email"), {
		target: { name: "username", value: "admin" },
	});
	fireEvent.change(screen.getByLabelText("Password"), {
		target: { name: "password", value: "secret" },
	});
	const form = screen.getByRole("button", { name: "Sign in" }).closest("form");
	await act(async () => {
		fireEvent.submit(form);
	});
	return form;
};

describe("Login exit transition", () => {
	beforeEach(() => {
		vi.useFakeTimers();
		vi.stubGlobal(
			"fetch",
			vi.fn(() => Promise.resolve({ ok: false, json: () => ({}) })),
		);
		mocks.motionAllowed.value = true;
		mocks.login.mockReset();
		mocks.setAuthState.mockReset();
		mocks.navigate.mockReset();
		mocks.prefetchRoute.mockReset();
		mocks.verifyTfa.mockReset();
		clearShellEntrance();
	});

	afterEach(() => {
		vi.useRealTimers();
		vi.unstubAllGlobals();
		clearShellEntrance();
	});

	it("navigates immediately without marking the page as leaving when motion is off", async () => {
		mocks.motionAllowed.value = false;
		mocks.login.mockResolvedValue({ success: true });
		const { container } = renderLogin();
		await fillAndSubmit();

		expect(mocks.navigate).toHaveBeenCalledTimes(1);
		expect(mocks.navigate).toHaveBeenCalledWith("/");
		expect(mocks.prefetchRoute).toHaveBeenCalledWith("/");
		expect(root(container).hasAttribute("data-login-leaving")).toBe(false);
		expect(consumeShellEntrance()).toBe(true);
	});

	it("marks the page as leaving and navigates only after the exit duration", async () => {
		mocks.login.mockResolvedValue({ success: true });
		const { container } = renderLogin();
		await fillAndSubmit();

		expect(root(container).hasAttribute("data-login-leaving")).toBe(true);
		expect(mocks.navigate).not.toHaveBeenCalled();

		await act(async () => {
			vi.advanceTimersByTime(LOGIN_EXIT_MS - 1);
		});
		expect(mocks.navigate).not.toHaveBeenCalled();

		await act(async () => {
			vi.advanceTimersByTime(1);
		});
		expect(mocks.navigate).toHaveBeenCalledTimes(1);
		expect(mocks.navigate).toHaveBeenCalledWith("/");
	});

	it("ignores a second submit while leaving", async () => {
		mocks.login.mockResolvedValue({ success: true });
		const form = await (async () => {
			renderLogin();
			return fillAndSubmit();
		})();

		expect(mocks.login).toHaveBeenCalledTimes(1);
		await act(async () => {
			fireEvent.submit(form);
		});
		expect(mocks.login).toHaveBeenCalledTimes(1);

		await act(async () => {
			vi.advanceTimersByTime(LOGIN_EXIT_MS * 2);
		});
		expect(mocks.navigate).toHaveBeenCalledTimes(1);
	});

	it("disables the submit button while leaving", async () => {
		mocks.login.mockResolvedValue({ success: true });
		renderLogin();
		await fillAndSubmit();
		expect(screen.getByRole("button", { name: "Sign in" })).toBeDisabled();
	});

	it("never navigates if unmounted during the exit", async () => {
		mocks.login.mockResolvedValue({ success: true });
		const { unmount } = renderLogin();
		await fillAndSubmit();
		unmount();

		await act(async () => {
			vi.advanceTimersByTime(LOGIN_EXIT_MS * 3);
		});
		expect(mocks.navigate).not.toHaveBeenCalled();
	});

	it("shows the error on a failed login without navigating or marking the entrance", async () => {
		mocks.login.mockResolvedValue({ success: false, error: "Bad credentials" });
		const { container } = renderLogin();
		await fillAndSubmit();

		expect(screen.getByText("Bad credentials")).toBeInTheDocument();
		expect(root(container).hasAttribute("data-login-leaving")).toBe(false);
		expect(screen.getByRole("button", { name: "Sign in" })).not.toBeDisabled();

		await act(async () => {
			vi.advanceTimersByTime(LOGIN_EXIT_MS * 3);
		});
		expect(mocks.navigate).not.toHaveBeenCalled();
		expect(consumeShellEntrance()).toBe(false);
	});

	it("runs the same exit after a successful two-factor verification", async () => {
		mocks.login.mockResolvedValue({ requiresTfa: true, tfaTicket: "ticket" });
		mocks.verifyTfa.mockResolvedValue({
			data: { token: "jwt", user: { id: "u1" } },
		});
		const { container } = renderLogin();
		await fillAndSubmit();

		expect(mocks.navigate).not.toHaveBeenCalled();
		fireEvent.change(screen.getByLabelText("Verification Code"), {
			target: { name: "token", value: "ABC123" },
		});
		const tfaForm = screen
			.getByRole("button", { name: "Verify Code" })
			.closest("form");
		await act(async () => {
			fireEvent.submit(tfaForm);
		});

		expect(mocks.verifyTfa).toHaveBeenCalledTimes(1);
		expect(mocks.setAuthState).toHaveBeenCalledWith("jwt", { id: "u1" });
		expect(root(container).hasAttribute("data-login-leaving")).toBe(true);
		expect(mocks.navigate).not.toHaveBeenCalled();
		expect(consumeShellEntrance()).toBe(true);

		await act(async () => {
			fireEvent.submit(tfaForm);
		});
		expect(mocks.verifyTfa).toHaveBeenCalledTimes(1);

		await act(async () => {
			vi.advanceTimersByTime(LOGIN_EXIT_MS);
		});
		expect(mocks.navigate).toHaveBeenCalledTimes(1);
		expect(mocks.navigate).toHaveBeenCalledWith("/");
	});
});
